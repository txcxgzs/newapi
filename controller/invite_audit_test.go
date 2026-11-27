package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCloudflareClientIPExtraction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("TRUSTED_PROXIES", "")

	router := gin.New()
	require.NoError(t, middleware.ConfigureTrustedProxies(router))
	router.GET("/ip", func(c *gin.Context) {
		meta := common.ExtractClientIPMeta(c)
		c.JSON(http.StatusOK, meta)
	})

	// 1. Direct from Cloudflare edge CIDR -> Nginx Docker bridge -> App
	req := httptest.NewRequest(http.MethodGet, "/ip", nil)
	req.RemoteAddr = "172.17.0.2:41234"
	req.Header.Set("CF-Connecting-IP", "198.51.100.77")
	req.Header.Set("CF-IPCountry", "SG")
	req.Header.Set("CF-Ray", "8abc12345-SIN")
	req.Header.Set("X-Forwarded-For", "198.51.100.77, 104.16.20.5")
	req.Header.Set("X-Real-IP", "104.16.20.5")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	var meta common.ClientIPMeta
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &meta))
	assert.Equal(t, "198.51.100.77", meta.IP)
	assert.Equal(t, "SG", meta.CFIPCountry)
	assert.True(t, meta.IsCloudflare)

	// 2. Direct from Cloudflare edge node without Nginx
	req2 := httptest.NewRequest(http.MethodGet, "/ip", nil)
	req2.RemoteAddr = "104.16.20.5:443"
	req2.Header.Set("CF-Connecting-IP", "203.0.113.45")
	req2.Header.Set("X-Forwarded-For", "203.0.113.45")
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &meta))
	assert.Equal(t, "203.0.113.45", meta.IP)
	assert.True(t, meta.IsCloudflare)

	// 3. Even if TRUSTED_PROXIES only lists local Nginx and Nginx put CF edge in X-Real-IP,
	// ExtractClientIPMeta must unwrap CF-Connecting-IP and never return a CF edge IP.
	t.Setenv("TRUSTED_PROXIES", "127.0.0.1")
	routerStrict := gin.New()
	require.NoError(t, middleware.ConfigureTrustedProxies(routerStrict))
	routerStrict.GET("/ip", func(c *gin.Context) {
		c.String(http.StatusOK, common.ExtractRealClientIP(c))
	})
	req3 := httptest.NewRequest(http.MethodGet, "/ip", nil)
	req3.RemoteAddr = "127.0.0.1:50000"
	req3.Header.Set("CF-Connecting-IP", "203.0.113.88")
	req3.Header.Set("X-Real-IP", "104.16.20.5")
	rec3 := httptest.NewRecorder()
	routerStrict.ServeHTTP(rec3, req3)
	assert.Equal(t, "203.0.113.88", rec3.Body.String())
}

func TestForceRecordLogIPUsesCloudflareClientIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, _ := newAuditTestDatabase(t, "sqlite", "")
	useLogExportDatabases(t, db, db, common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.User{}))

	prevLogConsume := common.LogConsumeEnabled
	prevForce := operation_setting.GetLogSetting().ForceRecordIpLog
	common.LogConsumeEnabled = true
	operation_setting.GetLogSetting().ForceRecordIpLog = true
	t.Cleanup(func() {
		common.LogConsumeEnabled = prevLogConsume
		operation_setting.GetLogSetting().ForceRecordIpLog = prevForce
	})

	u := model.User{Id: 77, Username: "cf-user", Password: "password123", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AffCode: "CF77"}
	require.NoError(t, db.Create(&u).Error)

	router := gin.New()
	require.NoError(t, middleware.ConfigureTrustedProxies(router))
	router.GET("/log-test", func(c *gin.Context) {
		c.Set("username", "cf-user")
		model.RecordErrorLog(c, 77, 1, "gpt-4o", "tok", "upstream err", 1, 1, false, "default", nil)
		model.RecordConsumeLog(c, 77, model.RecordConsumeLogParams{
			ChannelId: 1, ModelName: "gpt-4o", TokenName: "tok", Quota: 10,
		})
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/log-test", nil)
	req.RemoteAddr = "172.18.0.1:4444"
	req.Header.Set("CF-Connecting-IP", "203.0.113.99")
	req.Header.Set("CF-IPCountry", "JP")
	req.Header.Set("X-Forwarded-For", "203.0.113.99, 104.16.10.2")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var logs []model.Log
	require.NoError(t, db.Where("user_id = ?", 77).Order("id ASC").Find(&logs).Error)
	require.Len(t, logs, 2)
	assert.Equal(t, "203.0.113.99", logs[0].Ip)
	assert.Equal(t, "203.0.113.99", logs[1].Ip)
	assert.Contains(t, logs[0].Other, `"cf_country":"JP"`)
}

func TestInviteLookupAndDeviceFingerprintCollisionDetection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, _ := newAuditTestDatabase(t, "sqlite", "")
	useLogExportDatabases(t, db, db, common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserDeviceSnapshot{}, &model.InviteRiskRecord{}))

	inviter := model.User{
		Id:       10,
		Username: "inviter-alice",
		Password: "password123",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		AffCode:  "ALICE88",
		AffCount: 1,
	}
	require.NoError(t, db.Create(&inviter).Error)

	invitee := model.User{
		Id:        11,
		Username:  "invitee-bob",
		Password:  "password123",
		Role:      common.RoleCommonUser,
		Status:    common.UserStatusEnabled,
		AffCode:   "BOB11",
		InviterId: 10,
	}
	require.NoError(t, db.Create(&invitee).Error)

	fpPayload := `{"platform":"Win32","os_version":"15.0.0","browser":"Chrome 131","timezone":"Asia/Shanghai","screen_width":2560,"screen_height":1440,"color_depth":24,"hardware_concurrency":16,"device_memory":32,"canvas_hash":"canvas-abc123","webgl_vendor":"Google Inc. (NVIDIA)","webgl_renderer":"ANGLE (NVIDIA GeForce RTX 4070)","audio_hash":"audio-xyz789"}`

	router := gin.New()
	require.NoError(t, middleware.ConfigureTrustedProxies(router))
	router.POST("/aff-ping", func(c *gin.Context) {
		c.Set("id", 10)
		ReportUserDeviceFingerprint(c)
	})
	router.POST("/sim-register", func(c *gin.Context) {
		raw, _ := c.GetRawData()
		service.RecordInviteAttribution(c, 10, &invitee, "ALICE88", "password", raw, nil)
		c.Status(http.StatusOK)
	})
	router.GET("/lookup", LookupAffiliateCode)
	router.GET("/records", GetInviteRiskRecords)
	router.GET("/devices/:id", GetUserDeviceHistory)

	// Inviter copies referral link through Cloudflare
	req1 := httptest.NewRequest(http.MethodPost, "/aff-ping", strings.NewReader(`{"action":"aff_copy","aff_code":"ALICE88","device_fingerprint":`+fpPayload+`}`))
	req1.Header.Set("Content-Type", "application/json")
	req1.RemoteAddr = "104.16.88.1:443"
	req1.Header.Set("CF-Connecting-IP", "198.51.100.123")
	req1.Header.Set("CF-IPCountry", "TW")
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)
	require.Equal(t, http.StatusOK, rec1.Code)

	// Invitee signs up on the exact same device & CF real IP
	req2 := httptest.NewRequest(http.MethodPost, "/sim-register", strings.NewReader(fpPayload))
	req2.Header.Set("Content-Type", "application/json")
	req2.RemoteAddr = "172.17.0.1:443"
	req2.Header.Set("CF-Connecting-IP", "198.51.100.123")
	req2.Header.Set("CF-IPCountry", "TW")
	req2.Header.Set("X-Forwarded-For", "198.51.100.123, 172.64.10.2")
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	require.Equal(t, http.StatusOK, rec2.Code)

	// Query invite code owner & invitees
	recLookup := httptest.NewRecorder()
	router.ServeHTTP(recLookup, httptest.NewRequest(http.MethodGet, "/lookup?aff_code=ALICE88", nil))
	require.Equal(t, http.StatusOK, recLookup.Code)

	var lookupResp struct {
		Success bool `json:"success"`
		Data    struct {
			Found bool `json:"found"`
			Owner struct {
				ID       int    `json:"id"`
				Username string `json:"username"`
				AffCode  string `json:"aff_code"`
			} `json:"owner"`
			RiskRecords []model.InviteRiskRecord `json:"risk_records"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recLookup.Body.Bytes(), &lookupResp))
	assert.True(t, lookupResp.Success)
	assert.True(t, lookupResp.Data.Found)
	assert.Equal(t, "inviter-alice", lookupResp.Data.Owner.Username)
	require.Len(t, lookupResp.Data.RiskRecords, 1)

	risk := lookupResp.Data.RiskRecords[0]
	assert.Equal(t, "198.51.100.123", risk.InviterIP)
	assert.Equal(t, "198.51.100.123", risk.InviteeIP)
	assert.True(t, risk.SameIP)
	assert.True(t, risk.SameFingerprint)
	assert.True(t, risk.SameHardware)
	assert.Equal(t, "high", risk.RiskLevel)
	assert.Contains(t, risk.InviteeDeviceSummary, "RTX 4070")

	// Device timeline endpoint
	recDev := httptest.NewRecorder()
	router.ServeHTTP(recDev, httptest.NewRequest(http.MethodGet, "/devices/11", nil))
	require.Equal(t, http.StatusOK, recDev.Code)
	assert.Contains(t, recDev.Body.String(), "canvas-abc123")
}
