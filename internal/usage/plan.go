package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// planCache keeps the plan's display name ("Ultra", "Max") from
// ~/.claude.json. The file is large, so it is reread only when it changes,
// and only that one field is kept.
var planCache struct {
	sync.Mutex
	mod  time.Time
	name string
}

func planName() string {
	h, _ := os.UserHomeDir()
	path := filepath.Join(h, ".claude.json")
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	planCache.Lock()
	defer planCache.Unlock()
	if info.ModTime().Equal(planCache.mod) {
		return planCache.name
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return planCache.name
	}
	var cfg struct {
		OAuthAccount struct {
			PlanDisplayName string `json:"planDisplayName"`
		} `json:"oauthAccount"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return planCache.name
	}
	planCache.mod, planCache.name = info.ModTime(), cfg.OAuthAccount.PlanDisplayName
	return planCache.name
}
