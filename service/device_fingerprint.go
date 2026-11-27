package service

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

const (
	maxDeviceFingerprintRawBytes = 32 * 1024
)

// ClientDeviceFingerprint represents comprehensive browser/hardware telemetry
// collected client-side alongside auth, registration, and affiliate actions.
type ClientDeviceFingerprint struct {
	FingerprintVersion  int      `json:"fp_version,omitempty"`
	Platform            string   `json:"platform,omitempty"`
	OSVersion           string   `json:"os_version,omitempty"`
	Browser             string   `json:"browser,omitempty"`
	UserAgent           string   `json:"user_agent,omitempty"`
	AppVersion          string   `json:"app_version,omitempty"`
	Vendor              string   `json:"vendor,omitempty"`
	Language            string   `json:"language,omitempty"`
	Languages           []string `json:"languages,omitempty"`
	Timezone            string   `json:"timezone,omitempty"`
	TimezoneOffset      int      `json:"timezone_offset,omitempty"`
	ScreenWidth         int      `json:"screen_width,omitempty"`
	ScreenHeight        int      `json:"screen_height,omitempty"`
	AvailWidth          int      `json:"avail_width,omitempty"`
	AvailHeight         int      `json:"avail_height,omitempty"`
	ColorDepth          int      `json:"color_depth,omitempty"`
	PixelDepth          int      `json:"pixel_depth,omitempty"`
	DevicePixelRatio    float64  `json:"device_pixel_ratio,omitempty"`
	IsExtendedScreen    bool     `json:"is_extended_screen,omitempty"`
	HardwareConcurrency int      `json:"hardware_concurrency,omitempty"`
	DeviceMemory        float64  `json:"device_memory,omitempty"`
	MaxTouchPoints      int      `json:"max_touch_points,omitempty"`
	CanvasHash          string   `json:"canvas_hash,omitempty"`
	WebGLVendor         string   `json:"webgl_vendor,omitempty"`
	WebGLRenderer       string   `json:"webgl_renderer,omitempty"`
	WebGLHash           string   `json:"webgl_hash,omitempty"`
	AudioHash           string   `json:"audio_hash,omitempty"`
	FontsHash           string   `json:"fonts_hash,omitempty"`
	MediaDevicesSummary string   `json:"media_devices_summary,omitempty"`
	StorageFlags        string   `json:"storage_flags,omitempty"`
	ConnectionType      string   `json:"connection_type,omitempty"`
	ConnectionRTT       int      `json:"connection_rtt,omitempty"`
	DoNotTrack          string   `json:"do_not_track,omitempty"`
	WebDriver           bool     `json:"webdriver,omitempty"`
	PluginsCount        int      `json:"plugins_count,omitempty"`
	UADataArch          string   `json:"ua_arch,omitempty"`
	UADataBitness       string   `json:"ua_bitness,omitempty"`
	UADataModel         string   `json:"ua_model,omitempty"`
	UADataPlatform      string   `json:"ua_platform,omitempty"`
	UADataPlatformVer   string   `json:"ua_platform_version,omitempty"`
	UADataMobile        bool     `json:"ua_mobile,omitempty"`
	UADataFullVersion   string   `json:"ua_full_version,omitempty"`
	ClientFingerprintID string   `json:"client_fp_hash,omitempty"`
}

func truncateStr(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}

// ExtractClientFingerprintRaw resolves client device fingerprint JSON from an
// explicit payload field or X-Device-Fingerprint header (raw JSON or base64).
func ExtractClientFingerprintRaw(c *gin.Context, explicit json.RawMessage) json.RawMessage {
	if len(explicit) > 0 && string(explicit) != "null" {
		if len(explicit) <= maxDeviceFingerprintRawBytes {
			return explicit
		}
		return explicit[:maxDeviceFingerprintRawBytes]
	}
	if c == nil || c.Request == nil {
		return nil
	}
	hdr := strings.TrimSpace(c.Request.Header.Get("X-Device-Fingerprint"))
	if hdr == "" || len(hdr) > maxDeviceFingerprintRawBytes*2 {
		return nil
	}
	if strings.HasPrefix(hdr, "{") {
		raw := json.RawMessage(hdr)
		if json.Valid(raw) && len(raw) <= maxDeviceFingerprintRawBytes {
			return raw
		}
		return nil
	}
	if decoded, err := base64.StdEncoding.DecodeString(hdr); err == nil {
		if json.Valid(decoded) && len(decoded) <= maxDeviceFingerprintRawBytes {
			return json.RawMessage(decoded)
		}
	}
	return nil
}

func BuildDeviceSnapshot(c *gin.Context, user *model.User, action string, affCode string, clientFPRaw json.RawMessage, fallbackIPMeta *common.ClientIPMeta) *model.UserDeviceSnapshot {
	ipMeta := common.ExtractClientIPMeta(c)
	if ipMeta.IP == "" && fallbackIPMeta != nil {
		ipMeta = *fallbackIPMeta
	}

	var clientFP ClientDeviceFingerprint
	hasClientFP := false
	rawClean := ExtractClientFingerprintRaw(c, clientFPRaw)
	if len(rawClean) > 0 && json.Unmarshal(rawClean, &clientFP) == nil {
		hasClientFP = true
	}

	platform := truncateStr(firstNonEmpty(clientFP.UADataPlatform, clientFP.Platform, trimQuotes(ipMeta.SecCHUAPlatform)), 64)
	osVer := truncateStr(firstNonEmpty(clientFP.UADataPlatformVer, clientFP.OSVersion, trimQuotes(ipMeta.SecCHUAPlatformVersion)), 64)
	browser := truncateStr(firstNonEmpty(clientFP.UADataFullVersion, clientFP.Browser, trimQuotes(ipMeta.SecCHUA)), 128)
	ua := truncateStr(firstNonEmpty(ipMeta.UserAgent, clientFP.UserAgent), 512)
	langs := truncateStr(firstNonEmpty(strings.Join(clientFP.Languages, ","), clientFP.Language, ipMeta.AcceptLanguage), 255)
	screenRes := ""
	if clientFP.ScreenWidth > 0 && clientFP.ScreenHeight > 0 {
		screenRes = fmt.Sprintf("%dx%d", clientFP.ScreenWidth, clientFP.ScreenHeight)
	}
	dpr := ""
	if clientFP.DevicePixelRatio > 0 {
		dpr = fmt.Sprintf("%.2f", clientFP.DevicePixelRatio)
	}
	mem := ""
	if clientFP.DeviceMemory > 0 {
		mem = fmt.Sprintf("%.1f", clientFP.DeviceMemory)
	}

	var riskFlags []string
	if clientFP.WebDriver {
		riskFlags = append(riskFlags, "webdriver")
	}
	if hasClientFP && clientFP.CanvasHash == "" && clientFP.WebGLRenderer == "" {
		riskFlags = append(riskFlags, "no_graphics_fp")
	}
	if ipMeta.IsCloudflare {
		riskFlags = append(riskFlags, "cloudflare_proxied")
	}

	hwSeed := strings.Join([]string{
		clientFP.WebGLVendor,
		clientFP.WebGLRenderer,
		clientFP.CanvasHash,
		clientFP.AudioHash,
		screenRes,
		fmt.Sprintf("%d", clientFP.ColorDepth),
		fmt.Sprintf("%d", clientFP.HardwareConcurrency),
		mem,
		fmt.Sprintf("%d", clientFP.MaxTouchPoints),
		clientFP.FontsHash,
		clientFP.Timezone,
	}, "|")
	hwHash := ""
	if hasClientFP && strings.Trim(hwSeed, "|0") != "" {
		hwHash = shortSHA256(hwSeed)
	}

	fpHash := ""
	if hasClientFP {
		fpSeed := strings.Join([]string{
			hwHash,
			platform,
			osVer,
			clientFP.UADataArch,
			clientFP.UADataModel,
			clientFP.WebGLHash,
			langs,
			clientFP.StorageFlags,
			clientFP.MediaDevicesSummary,
		}, "|")
		fpHash = shortSHA256(fpSeed)
	} else if ua != "" || ipMeta.SecCHUAPlatform != "" {
		fpHash = "srv_" + shortSHA256(strings.Join([]string{ua, ipMeta.SecCHUAPlatform, ipMeta.SecCHUAModel, ipMeta.AcceptLanguage}, "|"))[:28]
	}

	combinedPayload := map[string]any{
		"network": map[string]any{
			"client_ip":                 ipMeta.IP,
			"ip_subnet":                 common.IPSubnetPrefix(ipMeta.IP),
			"cf_ipcountry":              ipMeta.CFIPCountry,
			"cf_ray":                    ipMeta.CFRay,
			"cf_connecting_ip":          ipMeta.CFConnectingIP,
			"is_cloudflare":             ipMeta.IsCloudflare,
			"x_forwarded_for":           ipMeta.XForwardedFor,
			"remote_addr":               ipMeta.RemoteAddr,
			"user_agent":                ua,
			"accept_language":           ipMeta.AcceptLanguage,
			"sec_ch_ua":                 ipMeta.SecCHUA,
			"sec_ch_ua_mobile":          ipMeta.SecCHUAMobile,
			"sec_ch_ua_platform":        ipMeta.SecCHUAPlatform,
			"sec_ch_ua_platform_ver":    ipMeta.SecCHUAPlatformVersion,
			"sec_ch_ua_arch":            ipMeta.SecCHUAArch,
			"sec_ch_ua_model":           ipMeta.SecCHUAModel,
			"sec_ch_ua_bitness":         ipMeta.SecCHUABitness,
			"sec_ch_ua_full_versions":   ipMeta.SecCHUAFullVersionList,
		},
	}
	if hasClientFP {
		combinedPayload["device"] = clientFP
	}
	rawJSONBytes, _ := json.Marshal(combinedPayload)
	rawJSONStr := string(rawJSONBytes)
	if len(rawJSONStr) > maxDeviceFingerprintRawBytes {
		rawJSONStr = rawJSONStr[:maxDeviceFingerprintRawBytes]
	}

	snap := &model.UserDeviceSnapshot{
		Action:              truncateStr(action, 32),
		AffCode:             truncateStr(affCode, 32),
		ClientIP:            truncateStr(ipMeta.IP, 64),
		IPSubnet:            truncateStr(common.IPSubnetPrefix(ipMeta.IP), 64),
		CFIPCountry:         truncateStr(ipMeta.CFIPCountry, 16),
		CFRay:               truncateStr(ipMeta.CFRay, 64),
		IsCloudflare:        ipMeta.IsCloudflare,
		XForwardedFor:       truncateStr(ipMeta.XForwardedFor, 255),
		RemoteAddr:          truncateStr(ipMeta.RemoteAddr, 64),
		FingerprintHash:     fpHash,
		HardwareHash:        hwHash,
		CanvasHash:          truncateStr(clientFP.CanvasHash, 64),
		WebGLVendor:         truncateStr(clientFP.WebGLVendor, 128),
		WebGLRenderer:       truncateStr(clientFP.WebGLRenderer, 255),
		AudioHash:           truncateStr(clientFP.AudioHash, 64),
		Platform:            platform,
		OSVersion:           osVer,
		Browser:             browser,
		Timezone:            truncateStr(clientFP.Timezone, 64),
		ScreenResolution:    screenRes,
		ColorDepth:          clientFP.ColorDepth,
		DevicePixelRatio:    dpr,
		Languages:           langs,
		HardwareConcurrency: clientFP.HardwareConcurrency,
		DeviceMemory:        mem,
		MaxTouchPoints:      clientFP.MaxTouchPoints,
		IsWebDriver:         clientFP.WebDriver,
		RiskFlags:           strings.Join(riskFlags, ","),
		UserAgent:           ua,
		RawDetailsJSON:      rawJSONStr,
		CreatedAt:           common.GetTimestamp(),
	}
	if user != nil {
		snap.UserID = user.Id
		snap.Username = truncateStr(user.Username, 64)
		snap.Role = user.Role
	}
	snap.DeviceSummary = BuildDeviceSummary(snap)
	return snap
}

func BuildDeviceSummary(snap *model.UserDeviceSnapshot) string {
	if snap == nil {
		return ""
	}
	var parts []string
	if osLabel := strings.TrimSpace(snap.Platform + " " + snap.OSVersion); osLabel != "" {
		parts = append(parts, osLabel)
	}
	if snap.Browser != "" {
		parts = append(parts, snap.Browser)
	}
	if snap.WebGLRenderer != "" {
		parts = append(parts, snap.WebGLRenderer)
	}
	if snap.ScreenResolution != "" {
		parts = append(parts, snap.ScreenResolution)
	}
	if snap.Timezone != "" {
		parts = append(parts, snap.Timezone)
	}
	if snap.CFIPCountry != "" {
		parts = append(parts, "CF:"+snap.CFIPCountry)
	}
	if len(parts) == 0 && snap.UserAgent != "" {
		parts = append(parts, snap.UserAgent)
	}
	return truncateStr(strings.Join(parts, " · "), 255)
}

// RecordUserDeviceEvent persists a device/IP telemetry snapshot and updates the
// user's summary telemetry columns (best-effort, non-blocking error tolerant).
func RecordUserDeviceEvent(c *gin.Context, user *model.User, action string, affCode string, clientFPRaw json.RawMessage, fallbackIPMeta *common.ClientIPMeta) *model.UserDeviceSnapshot {
	if user == nil || user.Id <= 0 {
		return nil
	}
	snap := BuildDeviceSnapshot(c, user, action, affCode, clientFPRaw, fallbackIPMeta)
	_ = model.CreateUserDeviceSnapshot(snap)
	isRegister := action == "register" || action == "oauth_register"
	model.UpdateUserNetworkTelemetry(user.Id, snap.ClientIP, snap.CFIPCountry, snap.FingerprintHash, isRegister)
	return snap
}

// RecordInviteAttribution stores the invitee's snapshot and builds a paired
// InviteRiskRecord comparing inviter vs invitee IP/subnet/fingerprint/hardware.
func RecordInviteAttribution(c *gin.Context, inviterID int, invitee *model.User, affCode string, registerMethod string, clientFPRaw json.RawMessage, fallbackIPMeta *common.ClientIPMeta) *model.InviteRiskRecord {
	if invitee == nil || invitee.Id <= 0 {
		return nil
	}
	action := "register"
	if registerMethod != "" && registerMethod != "password" {
		action = "oauth_register"
	}
	inviteeSnap := RecordUserDeviceEvent(c, invitee, action, affCode, clientFPRaw, fallbackIPMeta)
	if inviterID <= 0 {
		return nil
	}

	inviter, err := model.GetUserById(inviterID, false)
	if err != nil || inviter == nil {
		inviter = &model.User{Id: inviterID}
	}
	if affCode == "" {
		affCode = inviter.AffCode
	}

	inviterSnap, _ := model.GetLatestUserDeviceSnapshot(inviterID, []string{"aff_copy", "aff_visit", "login", "oauth_login", "register", "oauth_register"})
	rec := &model.InviteRiskRecord{
		AffCode:                truncateStr(affCode, 32),
		InviterID:              inviterID,
		InviterUsername:        truncateStr(inviter.Username, 64),
		InviteeID:              invitee.Id,
		InviteeUsername:        truncateStr(invitee.Username, 64),
		RegisterMethod:         truncateStr(firstNonEmpty(registerMethod, "password"), 32),
		InviteeIP:              inviteeSnap.ClientIP,
		InviteeSubnet:          inviteeSnap.IPSubnet,
		InviteeCFCountry:       inviteeSnap.CFIPCountry,
		InviteeFingerprintHash: inviteeSnap.FingerprintHash,
		InviteeHardwareHash:    inviteeSnap.HardwareHash,
		InviteeUserAgent:       inviteeSnap.UserAgent,
		InviteeDeviceSummary:   inviteeSnap.DeviceSummary,
		InviteeSnapshotJSON:    inviteeSnap.RawDetailsJSON,
		SuspiciousHeadless:     inviteeSnap.IsWebDriver,
		CreatedAt:              common.GetTimestamp(),
	}

	if inviterSnap != nil {
		rec.InviterIP = inviterSnap.ClientIP
		rec.InviterSubnet = inviterSnap.IPSubnet
		rec.InviterCFCountry = inviterSnap.CFIPCountry
		rec.InviterFingerprintHash = inviterSnap.FingerprintHash
		rec.InviterHardwareHash = inviterSnap.HardwareHash
		rec.InviterUserAgent = inviterSnap.UserAgent
		rec.InviterDeviceSummary = inviterSnap.DeviceSummary
		rec.InviterSnapshotJSON = inviterSnap.RawDetailsJSON
	} else {
		rec.InviterIP = firstNonEmpty(inviter.LastLoginIP, inviter.RegisterIP)
		rec.InviterSubnet = common.IPSubnetPrefix(rec.InviterIP)
		rec.InviterCFCountry = firstNonEmpty(inviter.LastLoginCFCountry, inviter.RegisterCFCountry)
		rec.InviterFingerprintHash = inviter.LastFingerprintHash
	}

	var reasons []string
	if rec.InviterIP != "" && rec.InviteeIP != "" && rec.InviterIP == rec.InviteeIP {
		rec.SameIP = true
		reasons = append(reasons, "same_ip")
	} else if rec.InviterSubnet != "" && rec.InviteeSubnet != "" && rec.InviterSubnet == rec.InviteeSubnet {
		rec.SameSubnet = true
		reasons = append(reasons, "same_subnet")
	}
	if rec.InviterFingerprintHash != "" && rec.InviteeFingerprintHash != "" &&
		!strings.HasPrefix(rec.InviterFingerprintHash, "srv_") &&
		rec.InviterFingerprintHash == rec.InviteeFingerprintHash {
		rec.SameFingerprint = true
		reasons = append(reasons, "same_fingerprint")
	}
	if rec.InviterHardwareHash != "" && rec.InviteeHardwareHash != "" && rec.InviterHardwareHash == rec.InviteeHardwareHash {
		rec.SameHardware = true
		reasons = append(reasons, "same_hardware")
	}
	if rec.SuspiciousHeadless {
		reasons = append(reasons, "headless_webdriver")
	}

	switch {
	case rec.SameFingerprint || rec.SameIP || rec.SuspiciousHeadless:
		rec.RiskLevel = "high"
	case rec.SameHardware || rec.SameSubnet:
		rec.RiskLevel = "medium"
	default:
		rec.RiskLevel = "none"
	}
	rec.RiskReasons = strings.Join(reasons, ",")

	_ = model.UpsertInviteRiskRecord(rec)
	return rec
}

func shortSHA256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:32]
}

func trimQuotes(s string) string {
	return strings.Trim(strings.TrimSpace(s), "\"")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
