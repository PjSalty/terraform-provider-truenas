package types

// NTPServer is a time server that TrueNAS sets its clock from.
type NTPServer struct {
	ID      int    `json:"id"`
	Address string `json:"address"`
	Burst   bool   `json:"burst"`
	IBurst  bool   `json:"iburst"`
	Prefer  bool   `json:"prefer"`
	MinPoll int64  `json:"minpoll"`
	MaxPoll int64  `json:"maxpoll"`
	// NTS is new in TrueNAS 27.0. An older server does not have it and reads
	// as false.
	NTS bool `json:"nts"`
}

// NTPServerRequest creates or updates a time server.
type NTPServerRequest struct {
	Address string `json:"address"`
	Burst   bool   `json:"burst"`
	IBurst  bool   `json:"iburst"`
	Prefer  bool   `json:"prefer"`
	MinPoll int64  `json:"minpoll"`
	MaxPoll int64  `json:"maxpoll"`
	// NTS is left out when nil. A server before 27.0 refuses the key.
	NTS *bool `json:"nts,omitempty"`
	// Force skips the check that the server answers. TrueNAS does not store it.
	Force bool `json:"force"`
}
