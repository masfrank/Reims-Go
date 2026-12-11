package guestenv

import (
	"regexp"
	"strings"

	"github.com/Nwflower/reims-go/internal/host"
)

var (
	localePattern      = regexp.MustCompile(`^[a-z]{2}(_[A-Z]{2})?(@[a-zA-Z0-9=._-]{1,32})?$`)
	languageTagPattern = regexp.MustCompile(`^[a-zA-Z]{2,3}(-[a-zA-Z0-9]{2,8})*$`)
)

var restrictedHostTZ = map[string]bool{
	"asia/shanghai":  true,
	"asia/chongqing": true,
	"asia/chungking": true,
	"asia/harbin":    true,
	"asia/urumqi":    true,
	"asia/kashgar":   true,
	"asia/hong_kong": true,
	"asia/macau":     true,
	"prc":            true,
}

var countryTimezoneMap = map[string]string{
	"US": "America/Los_Angeles",
	"JP": "Asia/Tokyo",
	"GB": "Europe/London",
	"UK": "Europe/London",
	"SG": "Asia/Singapore",
	"DE": "Europe/Berlin",
	"CA": "America/Toronto",
	"AU": "Australia/Sydney",
	"FR": "Europe/Paris",
	"NL": "Europe/Amsterdam",
	"KR": "Asia/Seoul",
	"TW": "Asia/Taipei",
	"IE": "Europe/Dublin",
	"CH": "Europe/Zurich",
	"SE": "Europe/Stockholm",
}

var englishLocaleByCountry = map[string]RegionProfile{
	"US": {Locale: "en_US", Languages: []string{"en-US", "en"}, Measurement: "US"},
	"GB": {Locale: "en_GB", Languages: []string{"en-GB", "en"}, Measurement: "Metric"},
	"UK": {Locale: "en_GB", Languages: []string{"en-GB", "en"}, Measurement: "Metric"},
	"AU": {Locale: "en_AU", Languages: []string{"en-AU", "en"}, Measurement: "Metric"},
	"CA": {Locale: "en_CA", Languages: []string{"en-CA", "en"}, Measurement: "Metric"},
	"SG": {Locale: "en_SG", Languages: []string{"en-SG", "en"}, Measurement: "Metric"},
	"IE": {Locale: "en_IE", Languages: []string{"en-IE", "en"}, Measurement: "Metric"},
}

var countryLocaleByCountry = map[string]RegionProfile{
	"US": {Locale: "en_US", Languages: []string{"en-US", "en"}, Measurement: "US"},
	"GB": {Locale: "en_GB", Languages: []string{"en-GB", "en"}, Measurement: "Metric"},
	"UK": {Locale: "en_GB", Languages: []string{"en-GB", "en"}, Measurement: "Metric"},
	"AU": {Locale: "en_AU", Languages: []string{"en-AU", "en"}, Measurement: "Metric"},
	"CA": {Locale: "en_CA", Languages: []string{"en-CA", "en"}, Measurement: "Metric"},
	"SG": {Locale: "en_SG", Languages: []string{"en-SG", "en"}, Measurement: "Metric"},
	"IE": {Locale: "en_IE", Languages: []string{"en-IE", "en"}, Measurement: "Metric"},
	"JP": {Locale: "ja_JP", Languages: []string{"ja-JP", "en-US"}, Measurement: "Metric"},
	"DE": {Locale: "de_DE", Languages: []string{"de-DE", "en-US"}, Measurement: "Metric"},
	"FR": {Locale: "fr_FR", Languages: []string{"fr-FR", "en-US"}, Measurement: "Metric"},
	"KR": {Locale: "ko_KR", Languages: []string{"ko-KR", "en-US"}, Measurement: "Metric"},
	"TW": {Locale: "zh_TW", Languages: []string{"zh-Hant-TW", "en-US"}, Measurement: "Metric"},
	"NL": {Locale: "nl_NL", Languages: []string{"nl-NL", "en-US"}, Measurement: "Metric"},
	"CH": {Locale: "de_CH", Languages: []string{"de-CH", "en-US"}, Measurement: "Metric"},
	"SE": {Locale: "sv_SE", Languages: []string{"sv-SE", "en-US"}, Measurement: "Metric"},
}

// IsChinaOrRestrictedHostTZ reports whether tz belongs to mainland China, Hong Kong, or Macau zones.
func IsChinaOrRestrictedHostTZ(tz string) bool {
	return restrictedHostTZ[strings.ToLower(strings.TrimSpace(tz))]
}

// ValidateLocale validates POSIX-style macOS AppleLocale identifiers (e.g. en_US).
func ValidateLocale(v string) bool {
	return localePattern.MatchString(strings.TrimSpace(v))
}

// ValidateLanguageTag validates BCP-47 language tags stored in AppleLanguages (e.g. en-US).
func ValidateLanguageTag(v string) bool {
	return languageTagPattern.MatchString(strings.TrimSpace(v))
}

// NormalizeLocaleMode returns a valid locale alignment mode, defaulting to english.
func NormalizeLocaleMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case LocaleModeEnglish:
		return LocaleModeEnglish
	case LocaleModeCountry:
		return LocaleModeCountry
	case LocaleModeOff:
		return LocaleModeOff
	default:
		return LocaleModeEnglish
	}
}

// ResolveProfile computes target timezone, locale, and languages from observed exit metadata.
func ResolveProfile(country, exitTZ, localeMode string) RegionProfile {
	cc := strings.ToUpper(strings.TrimSpace(country))
	if cc == "UK" {
		cc = "GB"
	}
	tz := strings.TrimSpace(exitTZ)
	if !host.ValidateIANATimezone(tz) {
		tz = countryTimezoneMap[cc]
	}
	if tz == "" && cc != "" {
		tz = "UTC"
	}

	tempUnit := "Celsius"
	switch cc {
	case "US", "BS", "BZ", "KY", "PW":
		tempUnit = "Fahrenheit"
	}
	force24h := true
	switch cc {
	case "US", "CA", "AU", "NZ", "PH", "IN":
		force24h = false
	}
	collation := "en"

	mode := NormalizeLocaleMode(localeMode)
	profile := RegionProfile{
		Country:         cc,
		Timezone:        tz,
		Measurement:     "Metric",
		TemperatureUnit: tempUnit,
		Force24HourTime: force24h,
		CollationOrder:  collation,
	}
	if mode == LocaleModeOff {
		return profile
	}

	var preset RegionProfile
	var found bool
	if mode == LocaleModeCountry {
		preset, found = countryLocaleByCountry[cc]
		switch cc {
		case "JP":
			profile.CollationOrder = "ja"
		case "KR":
			profile.CollationOrder = "ko"
		case "DE", "CH":
			profile.CollationOrder = "de"
		case "FR":
			profile.CollationOrder = "fr"
		case "SE":
			profile.CollationOrder = "sv"
		case "NL":
			profile.CollationOrder = "nl"
		case "TW", "HK", "MO":
			profile.CollationOrder = "zh"
		}
	} else {
		preset, found = englishLocaleByCountry[cc]
	}
	if found {
		profile.Locale = preset.Locale
		profile.Languages = append([]string(nil), preset.Languages...)
		profile.Measurement = preset.Measurement
		return profile
	}
	if mode == LocaleModeCountry && cc != "" {
		profile.Locale = "en_" + cc
		profile.Languages = []string{"en-" + cc, "en"}
		return profile
	}
	profile.Locale = "en_US"
	profile.Languages = []string{"en-US", "en"}
	if cc == "US" {
		profile.Measurement = "US"
	}
	return profile
}
