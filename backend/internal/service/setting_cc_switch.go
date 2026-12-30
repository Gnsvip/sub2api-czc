package service

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

func ccSwitchDownloadEnabled(settings map[string]string) bool {
	if value := settings[SettingKeyCCSwitchDownloadEnabled]; value != "" {
		return value == "true"
	}
	// Before the separate switch existed, hiding import also hid the guide's downloads.
	return settings[SettingKeyHideCcsImportButton] != "true"
}

// ValidateCCSwitchDownloadURL accepts a blank value for automatic official downloads.
// A custom address is only handed to the browser, never fetched by the server.
func ValidateCCSwitchDownloadURL(value string) error {
	if value == "" {
		return nil
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil ||
		strings.Contains(value, "\\") || strings.IndexFunc(value, unicode.IsSpace) >= 0 {
		return errors.New("CC Switch download URL must be an HTTPS URL without credentials, whitespace or backslashes")
	}
	if port := parsed.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return errors.New("invalid CC Switch download URL port")
		}
	}
	return nil
}

// GetCCSwitchDownloadSettings reads the current policy independently of the release
// cache. Do not include the configured address in public settings or when disabled.
func (s *SettingService) GetCCSwitchDownloadSettings(ctx context.Context) (enabled bool, customURL string, err error) {
	if s == nil || s.settingRepo == nil {
		return false, "", errors.New("CC Switch download settings unavailable")
	}
	settings, err := s.settingRepo.GetMultiple(ctx, []string{
		SettingKeyCCSwitchDownloadEnabled, SettingKeyCCSwitchDownloadURL, SettingKeyHideCcsImportButton,
		SettingKeyWhiteLabelEnabled,
	})
	if err != nil || !ccSwitchDownloadEnabled(settings) {
		return false, "", err
	}
	customURL = strings.TrimSpace(settings[SettingKeyCCSwitchDownloadURL])
	if isTrueSettingValue(settings[SettingKeyWhiteLabelEnabled]) && hasBundledBrand(customURL) {
		return false, "", nil
	}
	if err := ValidateCCSwitchDownloadURL(customURL); err != nil {
		return false, "", err
	}
	return true, customURL, nil
}
