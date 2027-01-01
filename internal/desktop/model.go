package desktop

import "encoding/json"

// ClientKeyEntry is one client API key with optional user label and creation timestamp.
type ClientKeyEntry struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	CreatedAt string `json:"createdAt"`
}

// ServiceSettings is the 服务 page.
type ServiceSettings struct {
	ListenMode       string           `json:"listenMode"`
	CustomHost       string           `json:"customHost"`
	Port             int              `json:"port"`
	ClientAPIKeys    []string         `json:"clientApiKeys"`
	ClientKeyEntries []ClientKeyEntry `json:"clientKeyEntries"`
	BaseKeys         []ClientKeyEntry `json:"-"`
	ProxyMode        string           `json:"proxyMode"`
	ProxyURL         string           `json:"proxyUrl"`
	RoutingStrategy  string           `json:"routingStrategy"`
	Debug            bool             `json:"debug"`
}

// Only the save request supplies a baseline. Never echo old keys to readers.
func (s *ServiceSettings) UnmarshalJSON(data []byte) error {
	type settings ServiceSettings
	in := struct {
		*settings
		BaseKeys []ClientKeyEntry `json:"baseKeys"`
	}{settings: (*settings)(s)}
	if err := json.Unmarshal(data, &in); err != nil {
		return err
	}
	s.BaseKeys = in.BaseKeys
	return nil
}

// Account is a browser-login record safe to show in the window.
type Account struct {
	ID                   string `json:"id"`
	Provider             string `json:"provider"`
	Label                string `json:"label"`
	NeedsReauthorization bool   `json:"needsReauthorization"`
}

// Status is the navbar control and the address clients should use.
type Status struct {
	Running         bool      `json:"running"`
	Action          string    `json:"action"`
	Address         string    `json:"address"`
	AllInterfaces   bool      `json:"allInterfaces"`
	RestartRequired bool      `json:"restartRequired"`
	SavedAddress    string    `json:"savedAddress"`
	Error           string    `json:"error"`
	ErrorDetail     *AppError `json:"errorDetail,omitempty"`
	LoginActive     bool      `json:"loginActive"`
}

// Listen is the host, port, and TLS actually bound or saved.
type Listen struct {
	Host       string
	Port       int
	TLSEnabled bool
	TLSCert    string
	TLSKey     string
}
