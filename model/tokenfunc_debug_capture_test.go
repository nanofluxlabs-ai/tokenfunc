package model

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// 抓包任务按用户选令牌：只返回该用户的令牌（新令牌在前），且选项结构里没有密钥
func TestListDebugCaptureTokenOptions(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN not configured")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "capture_token_test_"}})
	require.NoError(t, err)
	require.NoError(t, db.Migrator().DropTable(&Token{}))
	require.NoError(t, db.AutoMigrate(&Token{}))
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		require.NoError(t, db.Migrator().DropTable(&Token{}))
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	require.NoError(t, db.Create(&[]Token{
		{Id: 1, UserId: 7, Key: "key-a", Name: "alpha", Status: 1},
		{Id: 2, UserId: 8, Key: "key-b", Name: "other user", Status: 1},
		{Id: 3, UserId: 7, Key: "key-c", Name: "beta", Status: 2},
	}).Error)

	options, err := ListDebugCaptureTokenOptions(7)
	require.NoError(t, err)
	assert.Equal(t, []DebugCaptureTokenOption{{ID: 3, Name: "beta", Status: 2}, {ID: 1, Name: "alpha", Status: 1}}, options)

	empty, err := ListDebugCaptureTokenOptions(9)
	require.NoError(t, err)
	assert.NotNil(t, empty, "无令牌时返回空数组而不是 null，前端可直接渲染")
	assert.Empty(t, empty)
}
