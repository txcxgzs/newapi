package operation_setting

import (
	"fmt"
	"strconv"

	"github.com/QuantumNous/new-api/setting/config"
)

// MultiKeySetting controls multi-key failure threshold, temporary 429 cooldown,
// and per-channel key-switch caps within the global RetryTimes budget.
type MultiKeySetting struct {
	FailSwitchThreshold int `json:"fail_switch_threshold"`
	CooldownSeconds     int `json:"cooldown_seconds"`
	MaxSwitches         int `json:"max_switches"`
}

const (
	DefaultMultiKeyFailSwitchThreshold = 2
	MinMultiKeyFailSwitchThreshold     = 1
	MaxMultiKeyFailSwitchThreshold     = 20

	DefaultMultiKeyCooldownSeconds = 60
	MinMultiKeyCooldownSeconds     = 5
	MaxMultiKeyCooldownSeconds     = 3600

	DefaultMultiKeyMaxSwitches = 0
	MaxMultiKeyMaxSwitches     = 99
)

var multiKeySetting = MultiKeySetting{
	FailSwitchThreshold: DefaultMultiKeyFailSwitchThreshold,
	CooldownSeconds:     DefaultMultiKeyCooldownSeconds,
	MaxSwitches:         DefaultMultiKeyMaxSwitches,
}

func init() {
	config.GlobalConfig.Register("multi_key_setting", &multiKeySetting)
}

// GetMultiKeySetting returns the current multi-key failover settings normalized
// to safe bounds.
func GetMultiKeySetting() MultiKeySetting {
	s := multiKeySetting
	if s.FailSwitchThreshold < MinMultiKeyFailSwitchThreshold {
		s.FailSwitchThreshold = DefaultMultiKeyFailSwitchThreshold
	} else if s.FailSwitchThreshold > MaxMultiKeyFailSwitchThreshold {
		s.FailSwitchThreshold = MaxMultiKeyFailSwitchThreshold
	}
	if s.CooldownSeconds < MinMultiKeyCooldownSeconds {
		s.CooldownSeconds = DefaultMultiKeyCooldownSeconds
	} else if s.CooldownSeconds > MaxMultiKeyCooldownSeconds {
		s.CooldownSeconds = MaxMultiKeyCooldownSeconds
	}
	if s.MaxSwitches < 0 {
		s.MaxSwitches = 0
	} else if s.MaxSwitches > MaxMultiKeyMaxSwitches {
		s.MaxSwitches = MaxMultiKeyMaxSwitches
	}
	return s
}

// ValidateMultiKeyOption validates one multi_key_setting.* option value.
func ValidateMultiKeyOption(field string, raw string) error {
	val, err := strconv.Atoi(raw)
	if err != nil {
		return fmt.Errorf("multi_key_setting.%s must be an integer", field)
	}
	switch field {
	case "fail_switch_threshold":
		if val < MinMultiKeyFailSwitchThreshold || val > MaxMultiKeyFailSwitchThreshold {
			return fmt.Errorf("multi_key_setting.fail_switch_threshold must be between %d and %d", MinMultiKeyFailSwitchThreshold, MaxMultiKeyFailSwitchThreshold)
		}
	case "cooldown_seconds":
		if val < MinMultiKeyCooldownSeconds || val > MaxMultiKeyCooldownSeconds {
			return fmt.Errorf("multi_key_setting.cooldown_seconds must be between %d and %d", MinMultiKeyCooldownSeconds, MaxMultiKeyCooldownSeconds)
		}
	case "max_switches":
		if val < 0 || val > MaxMultiKeyMaxSwitches {
			return fmt.Errorf("multi_key_setting.max_switches must be between 0 and %d", MaxMultiKeyMaxSwitches)
		}
	default:
		return fmt.Errorf("unknown multi_key_setting option: %s", field)
	}
	return nil
}
