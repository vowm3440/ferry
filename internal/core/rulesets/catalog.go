// Package rulesets manages the core's offline SRS cache for both built-in catalog
// resources and user-configured remote HTTPS SRS rule-sets.
package rulesets

import "errors"

// Info describes one resource without exposing any local filesystem path.
type Info struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	UpdatedAt   int64  `json:"updatedAt"` // Unix milliseconds; successful file publication.
	SizeBytes   int64  `json:"sizeBytes"`
	Status      string `json:"status"` // missing, ready, updating, error, or invalid.
	Custom      bool   `json:"custom,omitempty"`
	AutoUpdate  bool   `json:"autoUpdate,omitempty"`
	UpdateHours int    `json:"updateHours,omitempty"`
}

const upstream = "https://raw.githubusercontent.com/SagerNet/"

var catalog = [...]Info{
	{ID: "geosite-cn", Name: "China domains", URL: upstream + "sing-geosite/rule-set/geosite-cn.srs", Status: "missing"},
	{ID: "geosite-non-cn", Name: "Non-China domains", URL: upstream + "sing-geosite/rule-set/geosite-geolocation-!cn.srs", Status: "missing"},
	{ID: "geoip-cn", Name: "China IP addresses", URL: upstream + "sing-geoip/rule-set/geoip-cn.srs", Status: "missing"},
	{ID: "geoip-private", Name: "Private IP addresses", URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geoip/private.srs", Status: "missing"},
	{ID: "ads", Name: "广告与跟踪", URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/category-ads-all.srs", Status: "missing"},
	{ID: "ads-annoyances", Name: "广告与弹窗干扰", URL: "https://raw.githubusercontent.com/hagezi/dns-blocklists/main/adblock/native.winoffice.txt", Status: "missing"},
	{ID: "ads-cn", Name: "中文广告与跟踪", URL: "https://raw.githubusercontent.com/AdguardTeam/FiltersRegistry/master/filters/filter_224_Chinese/filter.txt", Status: "missing"},
	{ID: "ads-malware", Name: "恶意软件域名", URL: "https://raw.githubusercontent.com/uBlockOrigin/uAssets/master/filters/badware.txt", Status: "missing"},
	{ID: "ads-privacy", Name: "隐私与跟踪", URL: "https://raw.githubusercontent.com/uBlockOrigin/uAssets/master/filters/privacy.txt", Status: "missing"},
}

// Catalog returns a copy of the built-in definitions. Sources are not editable.
func Catalog() []Info { return append([]Info(nil), catalog[:]...) }

func builtinDefinition(id string) (Info, error) {
	for _, item := range catalog {
		if item.ID == id {
			return item, nil
		}
	}
	return Info{}, errors.New("unknown rule-set ID")
}
