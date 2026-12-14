package types

// NFSShare represents an NFS share in TrueNAS.
type NFSShare struct {
	ID           int      `json:"id"`
	Path         string   `json:"path"`
	Aliases      []string `json:"aliases,omitempty"`
	Comment      string   `json:"comment,omitempty"`
	Hosts        []string `json:"hosts,omitempty"`
	ReadOnly     bool     `json:"ro"`
	MaprootUser  string   `json:"maproot_user,omitempty"`
	MaprootGroup string   `json:"maproot_group,omitempty"`
	MapallUser   string   `json:"mapall_user,omitempty"`
	MapallGroup  string   `json:"mapall_group,omitempty"`
	Security     []string `json:"security,omitempty"`
	Enabled      bool     `json:"enabled"`
	Networks     []string `json:"networks,omitempty"`
}

// NFSShareCreateRequest represents the request to create an NFS share.
type NFSShareCreateRequest struct {
	Path         string   `json:"path"`
	Aliases      []string `json:"aliases,omitempty"`
	Comment      string   `json:"comment,omitempty"`
	Hosts        []string `json:"hosts,omitempty"`
	ReadOnly     bool     `json:"ro"`
	MaprootUser  string   `json:"maproot_user,omitempty"`
	MaprootGroup string   `json:"maproot_group,omitempty"`
	MapallUser   string   `json:"mapall_user,omitempty"`
	MapallGroup  string   `json:"mapall_group,omitempty"`
	Security     []string `json:"security,omitempty"`
	Enabled      bool     `json:"enabled"`
	Networks     []string `json:"networks,omitempty"`
}

// NFSShareUpdateRequest represents the request to update an NFS share.
//
// Hosts, Networks and Security are omitzero, not omitempty: a nil list is left
// out and keeps what TrueNAS has, an empty one is sent as [] and clears it.
type NFSShareUpdateRequest struct {
	Path         string           `json:"path,omitempty"`
	Aliases      []string         `json:"aliases,omitempty"`
	Comment      *string          `json:"comment,omitempty"`
	Hosts        []string         `json:"hosts,omitzero"`
	ReadOnly     *bool            `json:"ro,omitempty"`
	MaprootUser  Nullable[string] `json:"maproot_user,omitzero"`
	MaprootGroup Nullable[string] `json:"maproot_group,omitzero"`
	MapallUser   Nullable[string] `json:"mapall_user,omitzero"`
	MapallGroup  Nullable[string] `json:"mapall_group,omitzero"`
	Security     []string         `json:"security,omitzero"`
	Enabled      *bool            `json:"enabled,omitempty"`
	Networks     []string         `json:"networks,omitzero"`
}
