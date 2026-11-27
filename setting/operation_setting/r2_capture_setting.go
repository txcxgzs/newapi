package operation_setting

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/setting/config"
)

const (
	R2CaptureModeAll        = "all"
	R2CaptureModeErrorsOnly = "errors_only"
	R2CaptureModeTargeted   = "targeted"

	DefaultR2CaptureMaxBodyKB    = 128
	MinR2CaptureMaxBodyKB        = 4
	MaxR2CaptureMaxBodyKB        = 4096
	DefaultR2CaptureMaxStorageMB = 1024
	MinR2CaptureMaxStorageMB     = 10
	MaxR2CaptureMaxStorageMB     = 10485760
)

// R2CaptureSetting controls request/response payload archiving into Cloudflare R2
// with Zstd compaction, media stripping, SSE stream reassembly, and rolling
// storage-budget eviction.
type R2CaptureSetting struct {
	Enabled          bool   `json:"enabled"`
	Endpoint         string `json:"endpoint"`
	Bucket           string `json:"bucket"`
	Region           string `json:"region"`
	AccessKeyID      string `json:"access_key_id"`
	SecretAccessKey  string `json:"secret_access_key"`
	PathPrefix       string `json:"path_prefix"`
	CaptureMode      string `json:"capture_mode"`
	TargetUserIDs    string `json:"target_user_ids"`
	TargetTokenIDs   string `json:"target_token_ids"`
	TargetChannelIDs string `json:"target_channel_ids"`
	MaxBodyKB        int    `json:"max_body_kb"`
	MaxStorageMB     int64  `json:"max_storage_mb"`
	StripMedia       bool   `json:"strip_media"`
	CompactSSE       bool   `json:"compact_sse"`
}

var r2CaptureSetting = R2CaptureSetting{
	Enabled:      false,
	Region:       "auto",
	PathPrefix:   "relay-captures",
	CaptureMode:  R2CaptureModeAll,
	MaxBodyKB:    DefaultR2CaptureMaxBodyKB,
	MaxStorageMB: DefaultR2CaptureMaxStorageMB,
	StripMedia:   true,
	CompactSSE:   true,
}

func init() {
	config.GlobalConfig.Register("r2_capture", &r2CaptureSetting)
}

// GetR2CaptureSetting returns a normalized copy of the current R2 capture configuration.
func GetR2CaptureSetting() R2CaptureSetting {
	s := r2CaptureSetting
	s.Endpoint = strings.TrimRight(strings.TrimSpace(s.Endpoint), "/")
	s.Bucket = strings.TrimSpace(s.Bucket)
	s.Region = strings.TrimSpace(s.Region)
	if s.Region == "" {
		s.Region = "auto"
	}
	s.AccessKeyID = strings.TrimSpace(s.AccessKeyID)
	s.SecretAccessKey = strings.TrimSpace(s.SecretAccessKey)
	s.PathPrefix = strings.Trim(strings.TrimSpace(s.PathPrefix), "/")
	if s.PathPrefix == "" {
		s.PathPrefix = "relay-captures"
	}
	switch strings.ToLower(strings.TrimSpace(s.CaptureMode)) {
	case R2CaptureModeErrorsOnly:
		s.CaptureMode = R2CaptureModeErrorsOnly
	case R2CaptureModeTargeted:
		s.CaptureMode = R2CaptureModeTargeted
	default:
		s.CaptureMode = R2CaptureModeAll
	}
	if s.MaxBodyKB < MinR2CaptureMaxBodyKB {
		s.MaxBodyKB = DefaultR2CaptureMaxBodyKB
	} else if s.MaxBodyKB > MaxR2CaptureMaxBodyKB {
		s.MaxBodyKB = MaxR2CaptureMaxBodyKB
	}
	if s.MaxStorageMB < MinR2CaptureMaxStorageMB {
		s.MaxStorageMB = DefaultR2CaptureMaxStorageMB
	} else if s.MaxStorageMB > MaxR2CaptureMaxStorageMB {
		s.MaxStorageMB = MaxR2CaptureMaxStorageMB
	}
	return s
}

// IsReady reports whether R2 capture is enabled and has valid S3 credentials.
func (s R2CaptureSetting) IsReady() bool {
	return s.Enabled &&
		strings.TrimSpace(s.Endpoint) != "" &&
		strings.TrimSpace(s.Bucket) != "" &&
		strings.TrimSpace(s.AccessKeyID) != "" &&
		strings.TrimSpace(s.SecretAccessKey) != ""
}

// MaxStorageBytes returns the configured storage upper bound in bytes.
func (s R2CaptureSetting) MaxStorageBytes() int64 {
	mb := s.MaxStorageMB
	if mb < MinR2CaptureMaxStorageMB {
		mb = DefaultR2CaptureMaxStorageMB
	}
	return mb * 1024 * 1024
}

// MaxBodyBytes returns the configured per-side text ceiling in bytes.
func (s R2CaptureSetting) MaxBodyBytes() int {
	kb := s.MaxBodyKB
	if kb < MinR2CaptureMaxBodyKB {
		kb = DefaultR2CaptureMaxBodyKB
	}
	return kb * 1024
}

func parseCaptureIDList(raw string) (map[int]struct{}, error) {
	tokens := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '|' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	if len(tokens) == 0 {
		return nil, nil
	}
	out := make(map[int]struct{}, len(tokens))
	for _, token := range tokens {
		id, err := strconv.Atoi(token)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid positive id %q", token)
		}
		out[id] = struct{}{}
	}
	return out, nil
}

// MatchesPreAttempt reports whether a request should attach a response capture writer.
func (s R2CaptureSetting) MatchesPreAttempt(userID int, tokenID int, channelID int) bool {
	if !s.IsReady() {
		return false
	}
	if s.CaptureMode != R2CaptureModeTargeted {
		// In "all" or "errors_only", also honor optional ID narrowing if any list is set.
		return s.matchesIDFiltersOrEmpty(userID, tokenID, channelID, true)
	}
	return s.matchesIDFiltersOrEmpty(userID, tokenID, channelID, false)
}

// MatchesFinalOutcome evaluates whether the finished request meets CaptureMode + scope.
func (s R2CaptureSetting) MatchesFinalOutcome(userID int, tokenID int, channelID int, httpStatus int) bool {
	if !s.MatchesPreAttempt(userID, tokenID, channelID) {
		return false
	}
	if s.CaptureMode == R2CaptureModeErrorsOnly {
		return httpStatus >= 400 || httpStatus == 0
	}
	return true
}

func (s R2CaptureSetting) matchesIDFiltersOrEmpty(userID int, tokenID int, channelID int, allowAllWhenEmpty bool) bool {
	users, _ := parseCaptureIDList(s.TargetUserIDs)
	tokens, _ := parseCaptureIDList(s.TargetTokenIDs)
	channels, _ := parseCaptureIDList(s.TargetChannelIDs)
	if len(users) == 0 && len(tokens) == 0 && len(channels) == 0 {
		return allowAllWhenEmpty
	}
	if _, ok := users[userID]; ok && userID > 0 {
		return true
	}
	if _, ok := tokens[tokenID]; ok && tokenID > 0 {
		return true
	}
	if _, ok := channels[channelID]; ok && channelID > 0 {
		return true
	}
	return false
}

// ValidateR2CaptureOption validates one r2_capture.* option value.
func ValidateR2CaptureOption(field string, value string) error {
	trimmed := strings.TrimSpace(value)
	switch field {
	case "enabled", "strip_media", "compact_sse", "secret_access_key", "access_key_id", "bucket", "region", "path_prefix":
		return nil
	case "endpoint":
		if trimmed == "" {
			return nil
		}
		parsed, err := url.Parse(trimmed)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
			return fmt.Errorf("r2_capture.endpoint must be a valid http:// or https:// URL")
		}
		return nil
	case "capture_mode":
		switch strings.ToLower(trimmed) {
		case "", R2CaptureModeAll, R2CaptureModeErrorsOnly, R2CaptureModeTargeted:
			return nil
		default:
			return fmt.Errorf("r2_capture.capture_mode must be all, errors_only, or targeted")
		}
	case "target_user_ids", "target_token_ids", "target_channel_ids":
		if _, err := parseCaptureIDList(trimmed); err != nil {
			return fmt.Errorf("r2_capture.%s: %w", field, err)
		}
		return nil
	case "max_body_kb":
		v, err := strconv.Atoi(trimmed)
		if err != nil || v < MinR2CaptureMaxBodyKB || v > MaxR2CaptureMaxBodyKB {
			return fmt.Errorf("r2_capture.max_body_kb must be between %d and %d", MinR2CaptureMaxBodyKB, MaxR2CaptureMaxBodyKB)
		}
		return nil
	case "max_storage_mb":
		v, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil || v < MinR2CaptureMaxStorageMB || v > MaxR2CaptureMaxStorageMB {
			return fmt.Errorf("r2_capture.max_storage_mb must be between %d and %d", MinR2CaptureMaxStorageMB, MaxR2CaptureMaxStorageMB)
		}
		return nil
	default:
		return fmt.Errorf("unknown r2_capture option: %s", field)
	}
}
