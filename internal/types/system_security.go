package types

// SystemSecurity is the system-wide security configuration.
type SystemSecurity struct {
	EnableFIPS     bool `json:"enable_fips"`
	EnableGPOSSTIG bool `json:"enable_gpos_stig"`
	// RequireNTS is new in TrueNAS 27.0, and nil on an older server.
	RequireNTS                *bool    `json:"require_nts"`
	MinPasswordAge            *int     `json:"min_password_age"`
	MaxPasswordAge            *int     `json:"max_password_age"`
	PasswordComplexityRuleset []string `json:"password_complexity_ruleset"`
	MinPasswordLength         *int     `json:"min_password_length"`
	PasswordHistoryLength     *int     `json:"password_history_length"`
}

// SystemSecurityUpdateRequest changes the system security configuration. Only
// the keys that are set are sent, and TrueNAS keeps the others. A null number
// removes the rule, and so does an empty ruleset.
type SystemSecurityUpdateRequest struct {
	EnableFIPS                *bool         `json:"enable_fips,omitempty"`
	EnableGPOSSTIG            *bool         `json:"enable_gpos_stig,omitempty"`
	RequireNTS                *bool         `json:"require_nts,omitempty"`
	MinPasswordAge            Nullable[int] `json:"min_password_age,omitzero"`
	MaxPasswordAge            Nullable[int] `json:"max_password_age,omitzero"`
	PasswordComplexityRuleset []string      `json:"password_complexity_ruleset,omitzero"`
	MinPasswordLength         Nullable[int] `json:"min_password_length,omitzero"`
	PasswordHistoryLength     Nullable[int] `json:"password_history_length,omitzero"`
}
