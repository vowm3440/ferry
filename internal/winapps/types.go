package winapps

type RunningApp struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Title       string `json:"title"`
	ProductName string `json:"productName"`
	PIDCount    int    `json:"pidCount"`
	HasWindow   bool   `json:"hasWindow"`
}
