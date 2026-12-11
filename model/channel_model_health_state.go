package model

import (
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"gorm.io/gorm/clause"
)

// ChannelModelHealthState 外部渠道上单个模型的健康态（TokenFunc 二开，PostgreSQL only）。
// 模型级证据（5xx、探测 4xx）只计入这里：连败达阈值后该模型在该渠道上暂停派发，其余模型照常；
// 该模型 relay 一次成功、定向复探成功或手动恢复即清除。模型名取请求里的原始模型名，与分发缓存键一致。
type ChannelModelHealthState struct {
	ChannelId    int    `json:"channel_id" gorm:"primaryKey;autoIncrement:false"`
	Model        string `json:"model" gorm:"primaryKey;type:varchar(255)"`
	Health       string `json:"health" gorm:"type:varchar(16);not null;default:'unknown'"`
	FailCount    int    `json:"fail_count" gorm:"not null;default:0"`
	SuccessCount int    `json:"success_count" gorm:"not null;default:0"`
	LastProbeAt  int64  `json:"last_probe_at" gorm:"not null;default:0"`
	LastError    string `json:"last_error" gorm:"type:varchar(512);not null;default:''"`
	// FailedSince 进入 failed 的时间，升级规则按它判断「短时间内多个模型一起坏」
	FailedSince int64 `json:"failed_since" gorm:"not null;default:0"`
	UpdatedAt   int64 `json:"updated_at" gorm:"not null;default:0"`
}

func (ChannelModelHealthState) TableName() string { return "channel_model_health_states" }

func (s *ChannelModelHealthState) pending() bool {
	return s.FailCount > 0 || s.Health == ChannelHealthFailed
}

// GetChannelModelHealthState 读单个 (渠道, 模型) 的健康态，没有记录时返回初始态
func GetChannelModelHealthState(channelId int, modelName string) (*ChannelModelHealthState, error) {
	var rows []*ChannelModelHealthState
	if err := DB.Where("channel_id = ? AND model = ?", channelId, modelName).Limit(1).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 1 {
		return rows[0], nil
	}
	return &ChannelModelHealthState{ChannelId: channelId, Model: modelName, Health: ChannelHealthUnknown}, nil
}

// SaveChannelModelHealthState 整行 upsert，并同步进程内的模型级集合；回到干净状态的行直接删除，表里只留有故障痕迹的模型
func SaveChannelModelHealthState(state *ChannelModelHealthState) error {
	state.UpdatedAt = common.GetTimestamp()
	if !state.pending() {
		if err := DB.Where("channel_id = ? AND model = ?", state.ChannelId, state.Model).Delete(&ChannelModelHealthState{}).Error; err != nil {
			return err
		}
		syncChannelModelHealthSets(state)
		return nil
	}
	err := DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "channel_id"}, {Name: "model"}},
		UpdateAll: true,
	}).Create(state).Error
	if err != nil {
		return err
	}
	syncChannelModelHealthSets(state)
	return nil
}

// GetChannelModelHealthStates 批量读有故障痕迹的模型（计数未清零或 failed），按渠道分组
func GetChannelModelHealthStates(channelIds []int) (map[int][]*ChannelModelHealthState, error) {
	out := make(map[int][]*ChannelModelHealthState, len(channelIds))
	if len(channelIds) == 0 {
		return out, nil
	}
	var rows []*ChannelModelHealthState
	if err := DB.Where("channel_id IN ?", channelIds).Order("channel_id, model").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ChannelId] = append(out[row.ChannelId], row)
	}
	return out, nil
}

// ListFailedChannelModels 渠道上处于 failed 的模型，最久没探测的在前（定向复探用）
func ListFailedChannelModels(channelId int, limit int) ([]*ChannelModelHealthState, error) {
	var rows []*ChannelModelHealthState
	query := DB.Where("channel_id = ? AND health = ?", channelId, ChannelHealthFailed).Order("last_probe_at ASC, model ASC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	err := query.Find(&rows).Error
	return rows, err
}

// DeleteChannelModelHealthStates 清掉渠道的全部模型级状态（手动恢复派发）；返回被清掉的 failed 模型
func DeleteChannelModelHealthStates(channelId int) ([]string, error) {
	var failed []string
	if err := DB.Model(&ChannelModelHealthState{}).Where("channel_id = ? AND health = ?", channelId, ChannelHealthFailed).Order("model").Pluck("model", &failed).Error; err != nil {
		return nil, err
	}
	if err := DB.Where("channel_id = ?", channelId).Delete(&ChannelModelHealthState{}).Error; err != nil {
		return nil, err
	}
	channelModelHealthMu.Lock()
	delete(channelModelPaused, channelId)
	delete(channelModelPending, channelId)
	channelModelHealthMu.Unlock()
	return failed, nil
}

// ---- 模型级集合（内存缓存分发路径与 relay 成功写库门槛用；DB 分发路径直接查表）----

var (
	channelModelHealthMu sync.RWMutex
	// channelModelPaused 渠道 → 在其上被屏蔽的模型
	channelModelPaused = map[int]map[string]struct{}{}
	// channelModelPending 渠道 → 有未清零失败计数或 failed 的模型；relay 成功只对这些写库
	channelModelPending = map[int]map[string]struct{}{}
)

func setModelMember(set map[int]map[string]struct{}, channelId int, modelName string, member bool) {
	models := set[channelId]
	if member {
		if models == nil {
			models = map[string]struct{}{}
			set[channelId] = models
		}
		models[modelName] = struct{}{}
		return
	}
	if models == nil {
		return
	}
	delete(models, modelName)
	if len(models) == 0 {
		delete(set, channelId)
	}
}

func syncChannelModelHealthSets(state *ChannelModelHealthState) {
	channelModelHealthMu.Lock()
	defer channelModelHealthMu.Unlock()
	setModelMember(channelModelPaused, state.ChannelId, state.Model, state.Health == ChannelHealthFailed)
	setModelMember(channelModelPending, state.ChannelId, state.Model, state.pending())
}

func reloadChannelModelHealthStates() {
	var rows []*ChannelModelHealthState
	err := DB.Table("channel_model_health_states").
		Joins("JOIN channels ON channels.id = channel_model_health_states.channel_id AND channels.is_external = ?", true).
		Select("channel_model_health_states.*").
		Find(&rows).Error
	if err != nil {
		common.SysLog("failed to reload channel model health states: " + err.Error())
		return
	}
	paused := map[int]map[string]struct{}{}
	pending := map[int]map[string]struct{}{}
	for _, row := range rows {
		setModelMember(paused, row.ChannelId, row.Model, row.Health == ChannelHealthFailed)
		setModelMember(pending, row.ChannelId, row.Model, row.pending())
	}
	channelModelHealthMu.Lock()
	channelModelPaused = paused
	channelModelPending = pending
	channelModelHealthMu.Unlock()
}

// modelHealthGateEnabled 模型级屏蔽开关；关掉后已有的模型级状态不再挡派发
func modelHealthGateEnabled() bool {
	return operation_setting.GetMonitorSetting().ExternalChannelModelHealthEnabled
}

func hasChannelModelPaused() bool {
	if !modelHealthGateEnabled() {
		return false
	}
	channelModelHealthMu.RLock()
	defer channelModelHealthMu.RUnlock()
	return len(channelModelPaused) > 0
}

// IsChannelModelDispatchPaused 该模型在该渠道上是否被屏蔽
func IsChannelModelDispatchPaused(channelId int, modelName string) bool {
	if modelName == "" || !modelHealthGateEnabled() {
		return false
	}
	channelModelHealthMu.RLock()
	defer channelModelHealthMu.RUnlock()
	_, paused := channelModelPaused[channelId][modelName]
	return paused
}

// IsChannelModelPending 该 (渠道, 模型) 是否有待 relay 成功清除的失败状态
func IsChannelModelPending(channelId int, modelName string) bool {
	if modelName == "" {
		return false
	}
	channelModelHealthMu.RLock()
	defer channelModelHealthMu.RUnlock()
	_, pending := channelModelPending[channelId][modelName]
	return pending
}

// excludeModelPausedAbilities DB 分发路径：去掉该模型在其上被屏蔽的渠道
func excludeModelPausedAbilities(abilities []Ability, modelName string) []Ability {
	if len(abilities) == 0 || modelName == "" || !modelHealthGateEnabled() {
		return abilities
	}
	ids := make([]int, 0, len(abilities))
	for _, ability := range abilities {
		ids = append(ids, ability.ChannelId)
	}
	var paused []int
	err := DB.Table("channel_model_health_states").
		Joins("JOIN channels ON channels.id = channel_model_health_states.channel_id AND channels.is_external = ?", true).
		Where("channel_model_health_states.channel_id IN ? AND channel_model_health_states.model = ? AND channel_model_health_states.health = ?", ids, modelName, ChannelHealthFailed).
		Pluck("channel_model_health_states.channel_id", &paused).Error
	if err != nil || len(paused) == 0 {
		return abilities
	}
	pausedSet := make(map[int]struct{}, len(paused))
	for _, id := range paused {
		pausedSet[id] = struct{}{}
	}
	kept := make([]Ability, 0, len(abilities))
	for _, ability := range abilities {
		if _, isPaused := pausedSet[ability.ChannelId]; isPaused {
			continue
		}
		kept = append(kept, ability)
	}
	return kept
}
