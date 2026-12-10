package response_header_setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseAllowlistAcceptsLinesAndCommasCaseInsensitively(t *testing.T) {
	set := ParseAllowlist("Content-Type\r\n  ETag , x-request-id\n\n,Vary")
	assert.Equal(t, map[string]struct{}{
		"content-type": {},
		"etag":         {},
		"x-request-id": {},
		"vary":         {},
	}, set)
	assert.Empty(t, ParseAllowlist(" \n , "))
}

func TestAllowlistSetFollowsSettingText(t *testing.T) {
	original := setting.DefaultAllowlist
	t.Cleanup(func() { setting.DefaultAllowlist = original })

	_, hasContentType := AllowlistSet()["content-type"]
	assert.True(t, hasContentType, "factory list keeps Content-Type")

	setting.DefaultAllowlist = "X-Only"
	set := AllowlistSet()
	assert.Equal(t, map[string]struct{}{"x-only": {}}, set)
}
