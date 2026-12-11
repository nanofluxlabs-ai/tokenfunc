package model

import (
	"fmt"
	"slices"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"gorm.io/gorm/clause"
)

// 渠道健康维度取值
const (
	ChannelHealthUnknown = "unknown"
	ChannelHealthOK      = "ok"
	ChannelHealthFailed  = "failed"
)

// ChannelHealthFailReasonModelMissing 模型级行的暂停原因：上游不提供该模型（配置问题），不计入升级
const ChannelHealthFailReasonModelMissing = "model_missing"

// ChannelHealthState 外部渠道的健康态（TokenFunc 二开，PostgreSQL only）。渠道级与模型级共用这一张表、同一套字段：
//   - model = ”：渠道级行。接口可用性（api）由 GET 探测决定，只作信息与触发推理确认；
//     推理可用性（inference）由定时测试 / relay 结果决定，failed 时整渠道「暂停派发」。
//   - model = 模型名：该模型在该渠道上的模型级行，只用推理维度字段（api 列恒为 unknown），failed 时只屏蔽该模型。
//     回到干净状态（计数清零、不 failed）的模型级行直接删除，表里只留有故障痕迹的模型。
//
// 暂停派发都不改 channels.status，分发时跳过，恢复后继续派发。计数持久化在这里，重启不丢；放独立表避免给上游 Channel 加高频写列。
type ChannelHealthState struct {
	ChannelId int `json:"channel_id" gorm:"primaryKey;autoIncrement:false"`
	// Model 为空是渠道级行；有值是模型级行（取请求里的原始模型名，与分发缓存键一致）
	Model                 string `json:"model" gorm:"primaryKey;type:varchar(255);not null;default:''"`
	ApiHealth             string `json:"api_health" gorm:"type:varchar(16);not null;default:'unknown'"`
	InferenceHealth       string `json:"inference_health" gorm:"type:varchar(16);not null;default:'unknown'"`
	ApiFailCount          int    `json:"api_fail_count" gorm:"not null;default:0"`
	ApiSuccessCount       int    `json:"api_success_count" gorm:"not null;default:0"`
	InferenceFailCount    int    `json:"inference_fail_count" gorm:"not null;default:0"`
	InferenceSuccessCount int    `json:"inference_success_count" gorm:"not null;default:0"`
	LastApiProbeAt        int64  `json:"last_api_probe_at" gorm:"not null;default:0"`
	LastInferenceProbeAt  int64  `json:"last_inference_probe_at" gorm:"not null;default:0"`
	LastApiError          string `json:"last_api_error" gorm:"type:varchar(512);not null;default:''"`
	LastInferenceError    string `json:"last_inference_error" gorm:"type:varchar(512);not null;default:''"`
	// FailedSince 推理维度进入 failed 的时间，升级规则按它判断「短时间内多个模型一起坏」
	FailedSince int64 `json:"failed_since" gorm:"not null;default:0"`
	// FailReason 模型级行的暂停原因：空 = 故障（5xx 等），model_missing = 上游不提供该模型（配置问题）
	FailReason string `json:"fail_reason" gorm:"type:varchar(32);not null;default:''"`
	UpdatedAt  int64  `json:"updated_at" gorm:"not null;default:0"`
	// DispatchPaused 派生字段，给前端直接用：渠道级行表示整渠道暂停，模型级行表示该模型被屏蔽
	DispatchPaused bool `json:"dispatch_paused" gorm:"-"`
}

func (ChannelHealthState) TableName() string { return "channel_health_states" }

// IsDispatchPaused 推理维度 failed 即暂停派发；api 维度只是信息（接口探测失败会触发一次推理确认，由确认结果决定）
func (s *ChannelHealthState) IsDispatchPaused() bool {
	return s.InferenceHealth == ChannelHealthFailed
}

// IsModelRow 是否模型级行
func (s *ChannelHealthState) IsModelRow() bool {
	return s.Model != ""
}

func (s *ChannelHealthState) fillDerived() {
	if s.ApiHealth == "" {
		s.ApiHealth = ChannelHealthUnknown
	}
	if s.InferenceHealth == "" {
		s.InferenceHealth = ChannelHealthUnknown
	}
	s.DispatchPaused = s.IsDispatchPaused()
}

// inferencePending 有待推理成功清除的状态：推理维度有未清零失败计数或处于 failed；渠道级行还包括 api failed（推理成功联动恢复）
func (s *ChannelHealthState) inferencePending() bool {
	if s.InferenceFailCount > 0 || s.InferenceHealth == ChannelHealthFailed {
		return true
	}
	return !s.IsModelRow() && s.ApiHealth == ChannelHealthFailed
}

// NewChannelHealthState 未探测过的渠道的渠道级初始态
func NewChannelHealthState(channelId int) *ChannelHealthState {
	return &ChannelHealthState{ChannelId: channelId, ApiHealth: ChannelHealthUnknown, InferenceHealth: ChannelHealthUnknown}
}

// GetChannelHealthState 读单个渠道的渠道级健康态，没有记录时返回初始态（不报错）
func GetChannelHealthState(channelId int) (*ChannelHealthState, error) {
	states, err := GetChannelHealthStates([]int{channelId})
	if err != nil {
		return nil, err
	}
	if state, ok := states[channelId]; ok {
		return state, nil
	}
	state := NewChannelHealthState(channelId)
	state.fillDerived()
	return state, nil
}

// GetChannelHealthStates 批量读渠道级健康态，只返回有记录的渠道
func GetChannelHealthStates(channelIds []int) (map[int]*ChannelHealthState, error) {
	out := make(map[int]*ChannelHealthState, len(channelIds))
	if len(channelIds) == 0 {
		return out, nil
	}
	var rows []*ChannelHealthState
	if err := DB.Where("channel_id IN ? AND model = ''", channelIds).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		row.fillDerived()
		out[row.ChannelId] = row
	}
	return out, nil
}

// SaveChannelHealthState 整行 upsert（渠道级或模型级），并同步进程内集合；回到干净状态的模型级行直接删除
func SaveChannelHealthState(state *ChannelHealthState) error {
	state.fillDerived()
	state.UpdatedAt = common.GetTimestamp()
	if state.IsModelRow() && !state.inferencePending() {
		if err := DB.Where("channel_id = ? AND model = ?", state.ChannelId, state.Model).Delete(&ChannelHealthState{}).Error; err != nil {
			return err
		}
		syncChannelHealthSets(state)
		return nil
	}
	err := DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "channel_id"}, {Name: "model"}},
		UpdateAll: true,
	}).Create(state).Error
	if err != nil {
		return err
	}
	syncChannelHealthSets(state)
	return nil
}

// AttachChannelHealthStates 给列表里的外部渠道装配渠道级健康态与有故障痕迹的模型；非外部渠道保持 nil
func AttachChannelHealthStates(channels []*Channel) error {
	ids := make([]int, 0, len(channels))
	for _, channel := range channels {
		if channel != nil && channel.GetIsExternal() {
			ids = append(ids, channel.Id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	states, err := GetChannelHealthStates(ids)
	if err != nil {
		return err
	}
	modelStates, err := GetChannelModelHealthStates(ids)
	if err != nil {
		return err
	}
	for _, channel := range channels {
		if channel == nil || !channel.GetIsExternal() {
			continue
		}
		channel.ModelHealthStates = modelStates[channel.Id]
		if state, ok := states[channel.Id]; ok {
			channel.HealthState = state
			continue
		}
		state := NewChannelHealthState(channel.Id)
		state.fillDerived()
		channel.HealthState = state
	}
	return nil
}

// DeleteOrphanChannelHealthRows 清掉已删除渠道留下的健康态（渠道级与模型级）与事件（探测任务每轮顺带执行，不改上游删除路径）
func DeleteOrphanChannelHealthRows() error {
	if err := DB.Exec("DELETE FROM channel_health_states WHERE channel_id NOT IN (SELECT id FROM channels)").Error; err != nil {
		return err
	}
	return DB.Exec("DELETE FROM channel_health_events WHERE channel_id NOT IN (SELECT id FROM channels)").Error
}

// ---- 模型级行 ----

// GetChannelModelHealthState 读单个 (渠道, 模型) 的模型级行，没有记录时返回初始态
func GetChannelModelHealthState(channelId int, modelName string) (*ChannelHealthState, error) {
	var rows []*ChannelHealthState
	if err := DB.Where("channel_id = ? AND model = ?", channelId, modelName).Limit(1).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 1 {
		rows[0].fillDerived()
		return rows[0], nil
	}
	state := &ChannelHealthState{ChannelId: channelId, Model: modelName, ApiHealth: ChannelHealthUnknown, InferenceHealth: ChannelHealthUnknown}
	state.fillDerived()
	return state, nil
}

// GetChannelModelHealthStates 批量读模型级行（表里只留有故障痕迹的模型），按渠道分组
func GetChannelModelHealthStates(channelIds []int) (map[int][]*ChannelHealthState, error) {
	out := make(map[int][]*ChannelHealthState, len(channelIds))
	if len(channelIds) == 0 {
		return out, nil
	}
	var rows []*ChannelHealthState
	if err := DB.Where("channel_id IN ? AND model <> ''", channelIds).Order("channel_id, model").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		row.fillDerived()
		out[row.ChannelId] = append(out[row.ChannelId], row)
	}
	return out, nil
}

// ListFailedChannelModels 渠道上被屏蔽（推理 failed）的模型级行，最久没探测的在前（定向复探与升级计数用）；limit <= 0 不限
func ListFailedChannelModels(channelId int, limit int) ([]*ChannelHealthState, error) {
	var rows []*ChannelHealthState
	query := DB.Where("channel_id = ? AND model <> '' AND inference_health = ?", channelId, ChannelHealthFailed).
		Order("last_inference_probe_at ASC, model ASC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	err := query.Find(&rows).Error
	for _, row := range rows {
		row.fillDerived()
	}
	return rows, err
}

// DeleteChannelModelHealthStates 清掉渠道的全部模型级行（手动恢复派发）；返回被清掉的 failed 模型
func DeleteChannelModelHealthStates(channelId int) ([]string, error) {
	var failed []string
	if err := DB.Model(&ChannelHealthState{}).Where("channel_id = ? AND model <> '' AND inference_health = ?", channelId, ChannelHealthFailed).
		Order("model").Pluck("model", &failed).Error; err != nil {
		return nil, err
	}
	if err := DB.Where("channel_id = ? AND model <> ''", channelId).Delete(&ChannelHealthState{}).Error; err != nil {
		return nil, err
	}
	channelDispatchPausedMu.Lock()
	delete(channelModelPaused, channelId)
	delete(channelModelPending, channelId)
	channelDispatchPausedMu.Unlock()
	return failed, nil
}

// ---- 暂停派发集合（内存缓存分发路径与 relay 成功写库门槛用；DB 分发路径直接查表）----

var (
	channelDispatchPausedMu sync.RWMutex
	// channelDispatchPaused 渠道级暂停的渠道
	channelDispatchPaused = map[int]struct{}{}
	// channelInferencePending 渠道级行有待推理成功清除的状态的渠道（推理计数 / 推理 failed / api failed）。
	// relay 成功只对这些渠道写库；与暂停集合一样随写入同步、随渠道缓存周期从库重建，重启和多实例都不丢。
	channelInferencePending = map[int]struct{}{}
	// channelModelPaused 渠道 → 在其上被屏蔽的模型
	channelModelPaused = map[int]map[string]struct{}{}
	// channelModelPending 渠道 → 有未清零失败计数或 failed 的模型
	channelModelPending = map[int]map[string]struct{}{}
)

func syncChannelHealthSets(state *ChannelHealthState) {
	channelDispatchPausedMu.Lock()
	defer channelDispatchPausedMu.Unlock()
	if state.IsModelRow() {
		setModelMember(channelModelPaused, state.ChannelId, state.Model, state.DispatchPaused)
		setModelMember(channelModelPending, state.ChannelId, state.Model, state.inferencePending())
		return
	}
	setMember(channelDispatchPaused, state.ChannelId, state.DispatchPaused)
	setMember(channelInferencePending, state.ChannelId, state.inferencePending())
}

func setMember(set map[int]struct{}, id int, member bool) {
	if member {
		set[id] = struct{}{}
		return
	}
	delete(set, id)
}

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

// IsChannelInferencePending 渠道级行是否有待 relay 成功清除的失败状态（推理计数 / 推理 failed / api failed）
func IsChannelInferencePending(channelId int) bool {
	channelDispatchPausedMu.RLock()
	defer channelDispatchPausedMu.RUnlock()
	_, pending := channelInferencePending[channelId]
	return pending
}

// IsChannelDispatchPaused 渠道是否因健康态被整渠道暂停派发
func IsChannelDispatchPaused(channelId int) bool {
	channelDispatchPausedMu.RLock()
	defer channelDispatchPausedMu.RUnlock()
	_, paused := channelDispatchPaused[channelId]
	return paused
}

// modelHealthGateEnabled 模型级屏蔽开关；关掉后已有的模型级状态不再挡派发
func modelHealthGateEnabled() bool {
	return operation_setting.GetMonitorSetting().ExternalChannelModelHealthEnabled
}

// IsChannelModelDispatchPaused 该模型在该渠道上是否被屏蔽
func IsChannelModelDispatchPaused(channelId int, modelName string) bool {
	if modelName == "" || !modelHealthGateEnabled() {
		return false
	}
	channelDispatchPausedMu.RLock()
	defer channelDispatchPausedMu.RUnlock()
	_, paused := channelModelPaused[channelId][modelName]
	return paused
}

// IsChannelModelPending 该 (渠道, 模型) 是否有待 relay 成功清除的失败状态
func IsChannelModelPending(channelId int, modelName string) bool {
	if modelName == "" {
		return false
	}
	channelDispatchPausedMu.RLock()
	defer channelDispatchPausedMu.RUnlock()
	_, pending := channelModelPending[channelId][modelName]
	return pending
}

// ReloadChannelHealthStates 从库重建渠道级与模型级的暂停 / 待清除集合；随渠道缓存同步周期执行，多实例靠这个收敛
func ReloadChannelHealthStates() {
	if DB == nil {
		return
	}
	var rows []*ChannelHealthState
	err := DB.Table("channel_health_states").
		Joins("JOIN channels ON channels.id = channel_health_states.channel_id AND channels.is_external = ?", true).
		Where("channel_health_states.api_health = ? OR channel_health_states.inference_health = ? OR channel_health_states.inference_fail_count > 0", ChannelHealthFailed, ChannelHealthFailed).
		Select("channel_health_states.*").
		Find(&rows).Error
	if err != nil {
		common.SysLog("failed to reload channel health states: " + err.Error())
		return
	}
	paused := make(map[int]struct{}, len(rows))
	pending := make(map[int]struct{}, len(rows))
	modelPaused := map[int]map[string]struct{}{}
	modelPending := map[int]map[string]struct{}{}
	for _, row := range rows {
		row.fillDerived()
		if row.IsModelRow() {
			setModelMember(modelPaused, row.ChannelId, row.Model, row.DispatchPaused)
			setModelMember(modelPending, row.ChannelId, row.Model, row.inferencePending())
			continue
		}
		setMember(paused, row.ChannelId, row.DispatchPaused)
		setMember(pending, row.ChannelId, row.inferencePending())
	}
	channelDispatchPausedMu.Lock()
	channelDispatchPaused = paused
	channelInferencePending = pending
	channelModelPaused = modelPaused
	channelModelPending = modelPending
	channelDispatchPausedMu.Unlock()
}

// excludeDispatchPausedIDs 内存缓存分发路径的 AND 门：去掉整渠道暂停的渠道，以及该模型在其上被屏蔽的渠道
func excludeDispatchPausedIDs(ids []int, modelName string) []int {
	gateModels := modelName != "" && modelHealthGateEnabled()
	channelDispatchPausedMu.RLock()
	defer channelDispatchPausedMu.RUnlock()
	if len(channelDispatchPaused) == 0 && (!gateModels || len(channelModelPaused) == 0) {
		return ids
	}
	kept := make([]int, 0, len(ids))
	for _, id := range ids {
		if _, paused := channelDispatchPaused[id]; paused {
			continue
		}
		if gateModels {
			if _, modelPaused := channelModelPaused[id][modelName]; modelPaused {
				continue
			}
		}
		kept = append(kept, id)
	}
	return kept
}

// excludeDispatchPausedAbilities DB 分发路径的 AND 门：一次查询同时命中渠道级行（model = ”）与该模型的模型级行，不依赖进程内集合
func excludeDispatchPausedAbilities(abilities []Ability, modelName string) []Ability {
	if len(abilities) == 0 {
		return abilities
	}
	ids := make([]int, 0, len(abilities))
	for _, ability := range abilities {
		ids = append(ids, ability.ChannelId)
	}
	models := []string{""}
	if modelName != "" && modelHealthGateEnabled() {
		models = append(models, modelName)
	}
	var paused []int
	err := DB.Table("channel_health_states").
		Joins("JOIN channels ON channels.id = channel_health_states.channel_id AND channels.is_external = ?", true).
		Where("channel_health_states.channel_id IN ? AND channel_health_states.model IN ?", ids, models).
		Where("channel_health_states.inference_health = ?", ChannelHealthFailed).
		Pluck("channel_health_states.channel_id", &paused).Error
	if err != nil || len(paused) == 0 {
		return abilities
	}
	kept := make([]Ability, 0, len(abilities))
	for _, ability := range abilities {
		if slices.Contains(paused, ability.ChannelId) {
			continue
		}
		kept = append(kept, ability)
	}
	return kept
}

// migrateChannelHealthStatePrimaryKey 把老表的主键 (channel_id) 改成 (channel_id, model)。
// AutoMigrate 只会补 model / failed_since 列（老行 model 自动为 ”，即渠道级行，无需回填），不会改主键；
// 这里按 PG 系统表判断当前主键列，已是复合主键时什么都不做，重复启动幂等。二开表，PostgreSQL only。
func migrateChannelHealthStatePrimaryKey() error {
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		return nil
	}
	var columns []string
	err := DB.Raw(`SELECT a.attname FROM pg_index i
		JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
		WHERE i.indrelid = 'channel_health_states'::regclass AND i.indisprimary`).Scan(&columns).Error
	if err != nil {
		return err
	}
	if slices.Contains(columns, "model") {
		return nil
	}
	var constraint string
	err = DB.Raw(`SELECT conname FROM pg_constraint WHERE conrelid = 'channel_health_states'::regclass AND contype = 'p'`).Scan(&constraint).Error
	if err != nil {
		return err
	}
	statement := "ALTER TABLE channel_health_states ADD PRIMARY KEY (channel_id, model)"
	if constraint != "" {
		statement = fmt.Sprintf("ALTER TABLE channel_health_states DROP CONSTRAINT %q, ADD PRIMARY KEY (channel_id, model)", constraint)
	}
	if err := DB.Exec(statement).Error; err != nil {
		return err
	}
	common.SysLog("channel_health_states primary key migrated to (channel_id, model)")
	return nil
}
