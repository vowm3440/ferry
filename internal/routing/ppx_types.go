package routing

import "ferry/internal/spec"

type PPXImportPreview struct {
	Token    string              `json:"token,omitempty"`
	Version  string              `json:"version,omitempty"`
	Sections []PPXSectionSummary `json:"sections"`
	Items    []PPXPreviewItem    `json:"items"`
	Summary  PPXImportSummary    `json:"summary"`
}

type PPXSectionSummary struct {
	ID          string   `json:"id"`
	Status      string   `json:"status"`
	Total       int      `json:"total"`
	Preserved   int      `json:"preserved"`
	Adapted     int      `json:"adapted"`
	Skipped     int      `json:"skipped"`
	ReasonCodes []string `json:"reasonCodes"`
}

type PPXPreviewItem struct {
	ID         string   `json:"id"`
	Section    string   `json:"section"`
	Name       string   `json:"name"`
	Status     string   `json:"status"`
	Selected   bool     `json:"selected"`
	ReasonCode string   `json:"reasonCode,omitempty"`
	Summary    string   `json:"summary"`
	HasAuth    bool     `json:"hasAuth,omitempty"`
	DependsOn  []string `json:"dependsOn,omitempty"`
}

type PPXImportSummary struct {
	Total            int `json:"total"`
	Preserved        int `json:"preserved"`
	Adapted          int `json:"adapted"`
	Skipped          int `json:"skipped"`
	ImportableNodes  int `json:"importableNodes"`
	ImportableChains int `json:"importableChains"`
	ImportableRules  int `json:"importableRules"`
}

// PPXBundle keeps candidate credentials in backend-only node outbounds.
type PPXBundle struct {
	Profile  PPXImportPreview
	Warnings []string
	Nodes    map[string]spec.Node
	Chains   map[string][]spec.Node
	Rules    map[string]spec.Rule
}
