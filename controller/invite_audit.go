package controller

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type reportDeviceFingerprintRequest struct {
	Action            string          `json:"action"`
	AffCode           string          `json:"aff_code"`
	DeviceFingerprint json.RawMessage `json:"device_fingerprint"`
}

// ReportUserDeviceFingerprint records the caller's latest Cloudflare-verified
// IP and comprehensive browser/hardware fingerprint snapshot (e.g. when visiting
// or copying their referral code link).
func ReportUserDeviceFingerprint(c *gin.Context) {
	id := c.GetInt("id")
	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var req reportDeviceFingerprintRequest
	_ = common.DecodeJson(c.Request.Body, &req)
	action := strings.TrimSpace(req.Action)
	if action == "" {
		action = "fingerprint_ping"
	}
	switch action {
	case "aff_visit", "aff_copy", "fingerprint_ping":
	default:
		action = "fingerprint_ping"
	}
	affCode := strings.TrimSpace(req.AffCode)
	if affCode == "" {
		affCode = user.AffCode
	}
	snap := service.RecordUserDeviceEvent(c, user, action, affCode, req.DeviceFingerprint, nil)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"client_ip":        snap.ClientIP,
			"cf_ipcountry":     snap.CFIPCountry,
			"fingerprint_hash": snap.FingerprintHash,
		},
	})
}

// LookupAffiliateCode resolves an invitation/referral code (`aff_code`) to
// its owner, owner's latest device/IP snapshot, and every invited user under it
// (combining rich InviteRiskRecord entries with any historical invitees).
func LookupAffiliateCode(c *gin.Context) {
	affCode := strings.TrimSpace(c.Query("aff_code"))
	if affCode == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "aff_code is required",
		})
		return
	}

	owner, err := model.GetUserByAffCode(affCode)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data": gin.H{
				"found": false,
			},
		})
		return
	}

	ownerSnap, _ := model.GetLatestUserDeviceSnapshot(owner.Id, []string{"aff_copy", "aff_visit", "login", "oauth_login", "register", "oauth_register"})
	riskRecords, totalRisks, _ := model.ListInviteRiskRecords(model.InviteRiskFilter{
		InviterID: owner.Id,
	}, 0, 200)

	seenInvitees := make(map[int]struct{}, len(riskRecords))
	for _, r := range riskRecords {
		seenInvitees[r.InviteeID] = struct{}{}
	}

	// Include any historical invitees created before InviteRiskRecord existed.
	allInvitees, _ := model.ListInviteesByInviterID(owner.Id, 200)
	type legacyInviteeItem struct {
		ID                 int    `json:"id"`
		Username           string `json:"username"`
		DisplayName        string `json:"display_name"`
		Status             int    `json:"status"`
		CreatedAt          int64  `json:"created_at"`
		RegisterIP         string `json:"register_ip"`
		RegisterCFCountry  string `json:"register_cf_country"`
		LastLoginIP        string `json:"last_login_ip"`
		LastLoginCFCountry string `json:"last_login_cf_country"`
		LastFingerprint    string `json:"last_fingerprint_hash"`
	}
	legacyInvitees := make([]legacyInviteeItem, 0)
	for _, u := range allInvitees {
		if _, ok := seenInvitees[u.Id]; ok {
			continue
		}
		legacyInvitees = append(legacyInvitees, legacyInviteeItem{
			ID:                 u.Id,
			Username:           u.Username,
			DisplayName:        u.DisplayName,
			Status:             u.Status,
			CreatedAt:          u.CreatedAt,
			RegisterIP:         u.RegisterIP,
			RegisterCFCountry:  u.RegisterCFCountry,
			LastLoginIP:        u.LastLoginIP,
			LastLoginCFCountry: u.LastLoginCFCountry,
			LastFingerprint:    u.LastFingerprintHash,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"found": true,
			"owner": gin.H{
				"id":                    owner.Id,
				"username":              owner.Username,
				"display_name":          owner.DisplayName,
				"email":                 owner.Email,
				"role":                  owner.Role,
				"status":                owner.Status,
				"aff_code":              owner.AffCode,
				"aff_count":             owner.AffCount,
				"aff_quota":             owner.AffQuota,
				"aff_history_quota":     owner.AffHistoryQuota,
				"created_at":            owner.CreatedAt,
				"last_login_at":         owner.LastLoginAt,
				"register_ip":           owner.RegisterIP,
				"register_cf_country":   owner.RegisterCFCountry,
				"last_login_ip":         owner.LastLoginIP,
				"last_login_cf_country": owner.LastLoginCFCountry,
				"last_fingerprint_hash": owner.LastFingerprintHash,
			},
			"owner_latest_device": ownerSnap,
			"risk_records":        riskRecords,
			"risk_total":          totalRisks,
			"legacy_invitees":     legacyInvitees,
		},
	})
}

// GetInviteRiskRecords returns paginated bidirectional IP + fingerprint referral
// risk records for administrator inspection.
func GetInviteRiskRecords(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	filter := model.InviteRiskFilter{
		AffCode:         c.Query("aff_code"),
		Username:        c.Query("username"),
		IP:              c.Query("ip"),
		FingerprintHash: c.Query("fingerprint_hash"),
		RiskLevel:       c.Query("risk_level"),
	}
	records, total, err := model.ListInviteRiskRecords(filter, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(records)
	common.ApiSuccess(c, pageInfo)
}

// GetUserDeviceHistory returns recent Cloudflare-verified IP and device
// fingerprint snapshots for a target user ID.
func GetUserDeviceHistory(c *gin.Context) {
	userID, err := strconv.Atoi(strings.TrimSpace(c.Param("id")))
	if err != nil || userID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "30"))
	records, err := model.ListUserDeviceSnapshots(userID, limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, records)
}
