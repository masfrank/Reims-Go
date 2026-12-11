package quarantine

// CategorySpec describes one recoverable guest cache quarantine category.
type CategorySpec struct {
	ID       string   `json:"id"`
	TitleKey string   `json:"title_key"`
	Paths    []string `json:"paths"`
}

// QuarantineItem records a single moved file or cache directory within a quarantine batch.
type QuarantineItem struct {
	Category        string `json:"category"`
	RelPath         string `json:"rel_path"`
	QuarantinedPath string `json:"quarantined_path,omitempty"`
	SizeBytes       int64  `json:"size_bytes"`
	MovedAt         int64  `json:"moved_at,omitempty"`
	Restored        bool   `json:"restored,omitempty"`
}

// QuarantineBatch tracks a reversible quarantine batch initiated by the user.
type QuarantineBatch struct {
	BatchID     string           `json:"batch_id"`
	Status      string           `json:"status"` // "pending" | "quarantined" | "restoring" | "restored" | "failed"
	Categories  []string         `json:"categories"`
	RequestedAt int64            `json:"requested_at"`
	CompletedAt int64            `json:"completed_at,omitempty"`
	RestoredAt  int64            `json:"restored_at,omitempty"`
	ItemCount   int              `json:"item_count"`
	TotalBytes  int64            `json:"total_bytes"`
	Error       string           `json:"error,omitempty"`
	Items       []QuarantineItem `json:"items,omitempty"`
}

// QuarantineReceipt is posted by the guest agent to /v1/quarantine-result after executing a batch.
type QuarantineReceipt struct {
	JobID      string           `json:"job_id"`
	Action     string           `json:"action"` // "quarantine" | "restore"
	BatchID    string           `json:"batch_id"`
	Status     string           `json:"status"` // "quarantined" | "restored" | "failed"
	Error      string           `json:"error,omitempty"`
	Items      []QuarantineItem `json:"items,omitempty"`
	ReportedAt int64            `json:"reported_at,omitempty"`
}

// Ledger persists reversible quarantine batches in the VM directory.
type Ledger struct {
	Version int               `json:"version"`
	Batches []QuarantineBatch `json:"batches,omitempty"`
}

var allowedCategories = []CategorySpec{
	{
		ID:       "claude_cli_cache",
		TitleKey: "shieldQuarantineCatClaudeCLI",
		Paths:    []string{"~/.claude/cache", "~/.claude/statsig", "~/Library/Caches/claude-cli-nodejs"},
	},
	{
		ID:       "claude_desktop_cache",
		TitleKey: "shieldQuarantineCatClaudeDesktop",
		Paths: []string{
			"~/Library/Application Support/Claude/Cache",
			"~/Library/Application Support/Claude/Code Cache",
			"~/Library/Application Support/Claude/GPUCache",
			"~/Library/Application Support/Claude/DawnGraphiteCache",
			"~/Library/Application Support/Claude/DawnWebGPUCache",
			"~/Library/Caches/com.anthropic.claudefordesktop",
		},
	},
	{
		ID:       "browser_cache",
		TitleKey: "shieldQuarantineCatBrowser",
		Paths: []string{
			"~/Library/Caches/Google/Chrome",
			"~/Library/Caches/com.apple.Safari",
			"~/Library/Containers/com.apple.Safari/Data/Library/Caches",
			"~/Library/Caches/company.thebrowser.Browser",
			"~/Library/Caches/com.microsoft.edgemac",
			"~/Library/Caches/com.brave.Browser",
			"~/Library/Caches/Firefox",
		},
	},
	{
		ID:       "network_url_cache",
		TitleKey: "shieldQuarantineCatNetwork",
		Paths: []string{
			"~/Library/Caches/com.apple.nsurlsessiond",
			"~/Library/Caches/CloudKit",
			"~/Library/Caches/GeoServices",
			"~/Library/Caches/com.apple.networkserviceproxy",
		},
	},
}

// AllowedCategories returns a fresh copy of all supported quarantine categories.
func AllowedCategories() []CategorySpec {
	out := make([]CategorySpec, len(allowedCategories))
	for i, c := range allowedCategories {
		out[i] = CategorySpec{
			ID:       c.ID,
			TitleKey: c.TitleKey,
			Paths:    append([]string(nil), c.Paths...),
		}
	}
	return out
}
