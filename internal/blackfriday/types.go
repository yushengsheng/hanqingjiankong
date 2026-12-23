// Package blackfriday collects public offers independently of market monitoring.
package blackfriday

import "time"

type Deal struct {
	Official  bool   `json:"official,omitempty"`
	Cat       string `json:"cat"`
	Name      string `json:"name"`
	Brand     string `json:"brand"`
	Spec      string `json:"spec"`
	Price     string `json:"price"`
	Orig      string `json:"orig"`
	Code      string `json:"code"`
	Region    string `json:"region"`
	Ends      string `json:"ends"`
	Expires   string `json:"expires"`
	ExpiresAt string `json:"expiresAt,omitempty"`
	URL       string `json:"url"`
	Note      string `json:"note"`
	Verified  string `json:"verified"`
	Src       string `json:"src"`
	Source    string `json:"source"`
	Kind      string `json:"kind"`
}

type feed struct {
	official  bool
	name, url string
	parse     func([]byte, time.Time) ([]Deal, error)
}

type Source struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Count int    `json:"count"`
}

type Snapshot struct {
	Updated    string   `json:"updated"`
	Checked    string   `json:"checked"`
	Refreshing bool     `json:"refreshing"`
	Stale      bool     `json:"stale"`
	Sources    []Source `json:"sources"`
	Items      []Deal   `json:"items"`
}
