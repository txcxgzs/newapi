package model

import (
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UserDeviceSnapshot stores verified Cloudflare IP metadata plus comprehensive
// client device fingerprint attributes captured on auth/affiliate actions.
type UserDeviceSnapshot struct {
	ID                  int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	UserID              int    `json:"user_id" gorm:"index"`
	Username            string `json:"username" gorm:"type:varchar(64);index"`
	Role                int    `json:"role"`
	Action              string `json:"action" gorm:"type:varchar(32);index"`
	AffCode             string `json:"aff_code" gorm:"type:varchar(32);index"`
	ClientIP            string `json:"client_ip" gorm:"type:varchar(64);index"`
	IPSubnet            string `json:"ip_subnet" gorm:"type:varchar(64);index"`
	CFIPCountry         string `json:"cf_ipcountry" gorm:"type:varchar(16)"`
	CFRay               string `json:"cf_ray" gorm:"type:varchar(64)"`
	IsCloudflare        bool   `json:"is_cloudflare"`
	XForwardedFor       string `json:"x_forwarded_for" gorm:"type:varchar(255)"`
	RemoteAddr          string `json:"remote_addr" gorm:"type:varchar(64)"`
	FingerprintHash     string `json:"fingerprint_hash" gorm:"type:varchar(64);index"`
	HardwareHash        string `json:"hardware_hash" gorm:"type:varchar(64);index"`
	CanvasHash          string `json:"canvas_hash" gorm:"type:varchar(64)"`
	WebGLVendor         string `json:"webgl_vendor" gorm:"type:varchar(128)"`
	WebGLRenderer       string `json:"webgl_renderer" gorm:"type:varchar(255)"`
	AudioHash           string `json:"audio_hash" gorm:"type:varchar(64)"`
	Platform            string `json:"platform" gorm:"type:varchar(64)"`
	OSVersion           string `json:"os_version" gorm:"type:varchar(64)"`
	Browser             string `json:"browser" gorm:"type:varchar(128)"`
	Timezone            string `json:"timezone" gorm:"type:varchar(64)"`
	ScreenResolution    string `json:"screen_resolution" gorm:"type:varchar(64)"`
	ColorDepth          int    `json:"color_depth"`
	DevicePixelRatio    string `json:"device_pixel_ratio" gorm:"type:varchar(16)"`
	Languages           string `json:"languages" gorm:"type:varchar(255)"`
	HardwareConcurrency int    `json:"hardware_concurrency"`
	DeviceMemory        string `json:"device_memory" gorm:"type:varchar(16)"`
	MaxTouchPoints      int    `json:"max_touch_points"`
	IsWebDriver         bool   `json:"is_webdriver"`
	RiskFlags           string `json:"risk_flags" gorm:"type:varchar(255)"`
	UserAgent           string `json:"user_agent" gorm:"type:varchar(512)"`
	DeviceSummary       string `json:"device_summary" gorm:"type:varchar(255)"`
	RawDetailsJSON      string `json:"raw_details_json" gorm:"type:text"`
	CreatedAt           int64  `json:"created_at" gorm:"bigint;index"`
}

// InviteRiskRecord pairs the inviter and invitee IP/fingerprint evidence at
// referral registration time for owner lookup and self-referral detection.
type InviteRiskRecord struct {
	ID                     int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	AffCode                string `json:"aff_code" gorm:"type:varchar(32);index"`
	InviterID              int    `json:"inviter_id" gorm:"index"`
	InviterUsername        string `json:"inviter_username" gorm:"type:varchar(64);index"`
	InviteeID              int    `json:"invitee_id" gorm:"uniqueIndex"`
	InviteeUsername        string `json:"invitee_username" gorm:"type:varchar(64);index"`
	RegisterMethod         string `json:"register_method" gorm:"type:varchar(32)"`
	InviterIP              string `json:"inviter_ip" gorm:"type:varchar(64);index"`
	InviterSubnet          string `json:"inviter_subnet" gorm:"type:varchar(64)"`
	InviterCFCountry       string `json:"inviter_cf_country" gorm:"type:varchar(16)"`
	InviterFingerprintHash string `json:"inviter_fingerprint_hash" gorm:"type:varchar(64);index"`
	InviterHardwareHash    string `json:"inviter_hardware_hash" gorm:"type:varchar(64)"`
	InviterUserAgent       string `json:"inviter_user_agent" gorm:"type:varchar(512)"`
	InviterDeviceSummary   string `json:"inviter_device_summary" gorm:"type:varchar(255)"`
	InviterSnapshotJSON    string `json:"inviter_snapshot_json" gorm:"type:text"`
	InviteeIP              string `json:"invitee_ip" gorm:"type:varchar(64);index"`
	InviteeSubnet          string `json:"invitee_subnet" gorm:"type:varchar(64)"`
	InviteeCFCountry       string `json:"invitee_cf_country" gorm:"type:varchar(16)"`
	InviteeFingerprintHash string `json:"invitee_fingerprint_hash" gorm:"type:varchar(64);index"`
	InviteeHardwareHash    string `json:"invitee_hardware_hash" gorm:"type:varchar(64)"`
	InviteeUserAgent       string `json:"invitee_user_agent" gorm:"type:varchar(512)"`
	InviteeDeviceSummary   string `json:"invitee_device_summary" gorm:"type:varchar(255)"`
	InviteeSnapshotJSON    string `json:"invitee_snapshot_json" gorm:"type:text"`
	SameIP                 bool   `json:"same_ip" gorm:"index"`
	SameSubnet             bool   `json:"same_subnet"`
	SameFingerprint        bool   `json:"same_fingerprint" gorm:"index"`
	SameHardware           bool   `json:"same_hardware"`
	SuspiciousHeadless     bool   `json:"suspicious_headless"`
	RiskLevel              string `json:"risk_level" gorm:"type:varchar(16);index"`
	RiskReasons            string `json:"risk_reasons" gorm:"type:varchar(255)"`
	CreatedAt              int64  `json:"created_at" gorm:"bigint;index"`
}

type InviteRiskFilter struct {
	AffCode         string
	Username        string
	IP              string
	FingerprintHash string
	RiskLevel       string
	InviterID       int
}

func CreateUserDeviceSnapshot(rec *UserDeviceSnapshot) error {
	if DB == nil || rec == nil || rec.UserID <= 0 {
		return nil
	}
	return DB.Create(rec).Error
}

func UpdateUserNetworkTelemetry(userID int, clientIP string, cfCountry string, fpHash string, isRegister bool) {
	if DB == nil || userID <= 0 {
		return
	}
	updates := map[string]any{}
	if clientIP != "" {
		if isRegister {
			updates["register_ip"] = clientIP
		}
		updates["last_login_ip"] = clientIP
	}
	if cfCountry != "" {
		if isRegister {
			updates["register_cf_country"] = cfCountry
		}
		updates["last_login_cf_country"] = cfCountry
	}
	if fpHash != "" {
		updates["last_fingerprint_hash"] = fpHash
	}
	if len(updates) == 0 {
		return
	}
	_ = DB.Model(&User{}).Where("id = ?", userID).Updates(updates).Error
}

func GetLatestUserDeviceSnapshot(userID int, preferredActions []string) (*UserDeviceSnapshot, error) {
	if DB == nil || userID <= 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var snap UserDeviceSnapshot
	if len(preferredActions) > 0 {
		if err := DB.Where("user_id = ? AND action IN ?", userID, preferredActions).
			Order("created_at DESC, id DESC").
			First(&snap).Error; err == nil {
			return &snap, nil
		}
	}
	if err := DB.Where("user_id = ?", userID).Order("created_at DESC, id DESC").First(&snap).Error; err != nil {
		return nil, err
	}
	return &snap, nil
}

func ListUserDeviceSnapshots(userID int, limit int) ([]UserDeviceSnapshot, error) {
	if DB == nil || userID <= 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var records []UserDeviceSnapshot
	err := DB.Where("user_id = ?", userID).Order("created_at DESC, id DESC").Limit(limit).Find(&records).Error
	return records, err
}

func UpsertInviteRiskRecord(rec *InviteRiskRecord) error {
	if DB == nil || rec == nil || rec.InviteeID <= 0 {
		return nil
	}
	return DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "invitee_id"}},
		UpdateAll: true,
	}).Create(rec).Error
}

func GetUserByAffCode(affCode string) (*User, error) {
	affCode = strings.TrimSpace(affCode)
	if DB == nil || affCode == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var user User
	if err := DB.Where("aff_code = ?", affCode).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

func ListInviteesByInviterID(inviterID int, limit int) ([]User, error) {
	if DB == nil || inviterID <= 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var users []User
	err := DB.Where("inviter_id = ?", inviterID).Order("id DESC").Limit(limit).Find(&users).Error
	return users, err
}

func ListInviteRiskRecords(filter InviteRiskFilter, startIdx int, num int) ([]InviteRiskRecord, int64, error) {
	if DB == nil {
		return nil, 0, nil
	}
	if num <= 0 || num > 100 {
		num = 20
	}
	q := DB.Model(&InviteRiskRecord{})
	if filter.InviterID > 0 {
		q = q.Where("inviter_id = ?", filter.InviterID)
	}
	if code := strings.TrimSpace(filter.AffCode); code != "" {
		q = q.Where("aff_code LIKE ?", "%"+code+"%")
	}
	if username := strings.TrimSpace(filter.Username); username != "" {
		q = q.Where("inviter_username LIKE ? OR invitee_username LIKE ?", "%"+username+"%", "%"+username+"%")
	}
	if ip := strings.TrimSpace(filter.IP); ip != "" {
		q = q.Where("inviter_ip LIKE ? OR invitee_ip LIKE ?", "%"+ip+"%", "%"+ip+"%")
	}
	if fp := strings.TrimSpace(filter.FingerprintHash); fp != "" {
		q = q.Where("inviter_fingerprint_hash LIKE ? OR invitee_fingerprint_hash LIKE ?", "%"+fp+"%", "%"+fp+"%")
	}
	if risk := strings.ToLower(strings.TrimSpace(filter.RiskLevel)); risk != "" && risk != "all" {
		q = q.Where("risk_level = ?", risk)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var records []InviteRiskRecord
	err := q.Order("created_at DESC, id DESC").Limit(num).Offset(startIdx).Find(&records).Error
	return records, total, err
}
