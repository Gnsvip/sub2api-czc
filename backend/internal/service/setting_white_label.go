package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// IsWhiteLabelEnabled reads the current setting for requests to the bundled
// guide. Old databases have no row. A failed read must not allow that guide.
func (s *SettingService) IsWhiteLabelEnabled(ctx context.Context) (bool, error) {
	if s == nil || s.settingRepo == nil {
		return false, errors.New("white label settings unavailable")
	}
	values, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyWhiteLabelEnabled})
	if err != nil {
		return false, err
	}
	return isTrueSettingValue(values[SettingKeyWhiteLabelEnabled]), nil
}

// Legacy installations may have copied the bundled guide or its contact
// details into site settings. Screen display fields only, never credentials,
// provider addresses, billing data, or the administrator's saved originals.
func hasBundledBrand(value string) bool {
	lower := strings.ToLower(value)
	return strings.Contains(lower, "aifxo") ||
		strings.Contains(lower, "1038539305") || strings.Contains(lower, "806012241") ||
		strings.Contains(lower, "/guide-content") || strings.Contains(lower, "/guide#support")
}

func (p *PublicSettings) applyWhiteLabel() {
	if hasBundledBrand(p.SiteName) || strings.TrimSpace(p.SiteName) == "" {
		p.SiteName = "Sub2API"
	}
	for _, value := range []*string{
		&p.SiteSubtitle, &p.APIBaseURL, &p.DocURL, &p.HomeContent,
		&p.PurchaseSubscriptionURL, &p.BalanceLowNotifyRechargeURL,
	} {
		if hasBundledBrand(*value) {
			*value = ""
		}
	}
	// Uploaded logos are opaque data, not URLs or text to search/modify.
	if !strings.HasPrefix(p.SiteLogo, "data:image/") && hasBundledBrand(p.SiteLogo) {
		p.SiteLogo = ""
	}
	if hasBundledBrand(p.ContactInfo) {
		lines := strings.Split(p.ContactInfo, "\n")
		retained := lines[:0]
		for _, line := range lines {
			if !hasBundledBrand(line) {
				retained = append(retained, line)
			}
		}
		p.ContactInfo = strings.TrimSpace(strings.Join(retained, "\n"))
	}
	p.CustomEndpoints = whiteLabelList(p.CustomEndpoints)
	p.CustomMenuItems = whiteLabelList(p.CustomMenuItems)
}

// Filter entries independently so a legacy link does not hide a site's own
// additional endpoints or menu items.
func whiteLabelList(raw string) string {
	if raw == "" || raw == "[]" {
		return raw
	}
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return "[]"
	}
	retained := items[:0]
	for _, item := range items {
		if !hasBundledBrand(string(item)) {
			retained = append(retained, item)
		}
	}
	if len(retained) == len(items) {
		return raw
	}
	filtered, err := json.Marshal(retained)
	if err != nil {
		return "[]"
	}
	return string(filtered)
}
