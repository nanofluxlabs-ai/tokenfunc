package common

import (
	"context"
	"crypto/subtle"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
)

type verificationValue struct {
	code string
	time time.Time
}

const (
	EmailVerificationPurpose = "v"
	PasswordResetPurpose     = "r"

	// 多副本部署下发码与校验可能落在不同实例，验证码必须存共享的 Redis；
	// 未启用 Redis 时才退回进程内存。
	verificationRedisKeyPrefix = "tokenfunc:verification:"
)

var verificationMutex sync.Mutex
var verificationMap map[string]verificationValue
var verificationMapMaxSize = 10
var VerificationValidMinutes = 10

func GenerateVerificationCode(length int) string {
	code := uuid.New().String()
	code = strings.Replace(code, "-", "", -1)
	if length == 0 {
		return code
	}
	return code[:length]
}

func verificationRedisKey(key string, purpose string) string {
	return verificationRedisKeyPrefix + purpose + ":" + key
}

func RegisterVerificationCodeWithKey(key string, code string, purpose string) {
	if RedisEnabled {
		// 不走 RedisSet：它在 debug 模式会把 value（验证码）打进日志
		ttl := time.Duration(VerificationValidMinutes) * time.Minute
		err := RDB.Set(context.Background(), verificationRedisKey(key, purpose), code, ttl).Err()
		if err == nil {
			return
		}
		SysError(LogText("failed to store verification code in Redis, falling back to memory: %s", err.Error()))
	}
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	verificationMap[purpose+key] = verificationValue{
		code: code,
		time: time.Now(),
	}
	if len(verificationMap) > verificationMapMaxSize {
		removeExpiredPairs()
	}
}

func VerifyCodeWithKey(key string, code string, purpose string) bool {
	if RedisEnabled {
		stored, err := RDB.Get(context.Background(), verificationRedisKey(key, purpose)).Result()
		if err == nil {
			return subtle.ConstantTimeCompare([]byte(stored), []byte(code)) == 1
		}
		if !errors.Is(err, redis.Nil) {
			SysError(LogText("failed to read verification code from Redis, falling back to memory: %s", err.Error()))
		}
		// Redis 未命中或不可用时查内存，覆盖写入阶段曾回退到内存的情形
	}
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	value, okay := verificationMap[purpose+key]
	now := time.Now()
	if !okay || int(now.Sub(value.time).Seconds()) >= VerificationValidMinutes*60 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(value.code), []byte(code)) == 1
}

// consumeVerificationCodeScript 原子地取出并删除验证码：多副本下两次并发校验只能有一次拿到值，
// 不依赖 Redis 6.2 的 GETDEL。
var consumeVerificationCodeScript = redis.NewScript(`local v = redis.call('GET', KEYS[1]) if v then redis.call('DEL', KEYS[1]) end return v`)

// ConsumeCodeWithKey atomically verifies and removes a single-use code so
// concurrent requests cannot replay the same token.
// 二开：RedisEnabled 时在 Redis 侧原子取出后再常量时间比较，比对失败也不再保留（一次性 token）；
// Redis 未命中或不可用时回落到进程内存，覆盖写入阶段曾回退到内存的情形。
func ConsumeCodeWithKey(key string, code string, purpose string) bool {
	if RedisEnabled {
		stored, err := consumeVerificationCodeScript.Run(context.Background(), RDB, []string{verificationRedisKey(key, purpose)}).Text()
		if err == nil {
			return subtle.ConstantTimeCompare([]byte(stored), []byte(code)) == 1
		}
		if !errors.Is(err, redis.Nil) {
			SysError(LogText("failed to consume verification code from Redis, falling back to memory: %s", err.Error()))
		}
	}
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	mapKey := purpose + key
	value, okay := verificationMap[mapKey]
	now := time.Now()
	if !okay || int(now.Sub(value.time).Seconds()) >= VerificationValidMinutes*60 {
		if okay {
			delete(verificationMap, mapKey)
		}
		return false
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(value.code)) != 1 {
		return false
	}
	delete(verificationMap, mapKey)
	return true
}

func DeleteKey(key string, purpose string) {
	if RedisEnabled {
		if err := RDB.Del(context.Background(), verificationRedisKey(key, purpose)).Err(); err != nil {
			SysError(LogText("failed to delete verification code from Redis: %s", err.Error()))
		}
	}
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	delete(verificationMap, purpose+key)
}

// no lock inside, so the caller must lock the verificationMap before calling!
func removeExpiredPairs() {
	now := time.Now()
	for key := range verificationMap {
		if int(now.Sub(verificationMap[key].time).Seconds()) >= VerificationValidMinutes*60 {
			delete(verificationMap, key)
		}
	}
}

func init() {
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	verificationMap = make(map[string]verificationValue)
}
