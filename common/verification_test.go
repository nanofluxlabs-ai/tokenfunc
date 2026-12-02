package common

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 用 miniredis 顶替 RDB，并清空进程内存 map，模拟独立实例。
func useVerificationMiniRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	previousEnabled, previousClient := RedisEnabled, RDB
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	require.NoError(t, client.Ping(context.Background()).Err())
	RedisEnabled, RDB = true, client
	t.Cleanup(func() {
		_ = client.Close()
		RedisEnabled, RDB = previousEnabled, previousClient
	})
	return server
}

func resetVerificationMemory() {
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	verificationMap = make(map[string]verificationValue)
}

// 多副本回归：发码实例与校验实例不共享内存，只共享 Redis。
func TestVerifyCodeWithKeySharedViaRedisAcrossInstances(t *testing.T) {
	server := useVerificationMiniRedis(t)
	resetVerificationMemory()

	RegisterVerificationCodeWithKey("user@example.com", "abc123", EmailVerificationPurpose)
	resetVerificationMemory() // 切换到"另一台实例"

	assert.True(t, VerifyCodeWithKey("user@example.com", "abc123", EmailVerificationPurpose))
	assert.False(t, VerifyCodeWithKey("user@example.com", "ABC123", EmailVerificationPurpose), "大小写不同应校验失败")
	assert.False(t, VerifyCodeWithKey("user@example.com", "abc123", PasswordResetPurpose), "purpose 不同应隔离")
	assert.False(t, VerifyCodeWithKey("other@example.com", "abc123", EmailVerificationPurpose))

	ttl := server.TTL(verificationRedisKey("user@example.com", EmailVerificationPurpose))
	assert.Equal(t, time.Duration(VerificationValidMinutes)*time.Minute, ttl)

	server.FastForward(time.Duration(VerificationValidMinutes) * time.Minute)
	assert.False(t, VerifyCodeWithKey("user@example.com", "abc123", EmailVerificationPurpose), "到期后应失效")
}

func TestDeleteKeyRemovesRedisCode(t *testing.T) {
	useVerificationMiniRedis(t)
	resetVerificationMemory()

	RegisterVerificationCodeWithKey("user@example.com", "token-1", PasswordResetPurpose)
	require.True(t, VerifyCodeWithKey("user@example.com", "token-1", PasswordResetPurpose))

	DeleteKey("user@example.com", PasswordResetPurpose)
	assert.False(t, VerifyCodeWithKey("user@example.com", "token-1", PasswordResetPurpose), "消费后不可重放")
}

func TestVerifyCodeWithKeyMemoryFallbackWhenRedisDisabled(t *testing.T) {
	previousEnabled, previousClient := RedisEnabled, RDB
	RedisEnabled, RDB = false, nil
	t.Cleanup(func() { RedisEnabled, RDB = previousEnabled, previousClient })
	resetVerificationMemory()

	RegisterVerificationCodeWithKey("user@example.com", "abc123", EmailVerificationPurpose)
	assert.True(t, VerifyCodeWithKey("user@example.com", "abc123", EmailVerificationPurpose))
	assert.False(t, VerifyCodeWithKey("user@example.com", "wrong", EmailVerificationPurpose))

	DeleteKey("user@example.com", EmailVerificationPurpose)
	assert.False(t, VerifyCodeWithKey("user@example.com", "abc123", EmailVerificationPurpose))
}
