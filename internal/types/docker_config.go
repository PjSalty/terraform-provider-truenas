package types

// DockerConfig is the configuration of the apps service.
type DockerConfig struct {
	// Pool is null while the apps service has no pool, which means it is off.
	Pool               *string             `json:"pool"`
	EnableImageUpdates bool                `json:"enable_image_updates"`
	AddressPools       []DockerAddressPool `json:"address_pools"`
	CIDRv6             string              `json:"cidr_v6"`
	// NVIDIA is nil on TrueNAS 27.0 and newer, where the setting belongs to
	// system.advanced.
	NVIDIA          *bool                  `json:"nvidia"`
	RegistryMirrors []DockerRegistryMirror `json:"registry_mirrors"`

	// A server before 27.0 keeps two lists in place of RegistryMirrors. The
	// client fills RegistryMirrors from them, insecure ones first, and sets
	// SplitMirrors, because such a server does not keep the order between them.
	SecureRegistryMirrors   []string `json:"secure_registry_mirrors"`
	InsecureRegistryMirrors []string `json:"insecure_registry_mirrors"`
	SplitMirrors            bool     `json:"-"`
}

// DockerAddressPool is a range that the networks of apps are taken from.
type DockerAddressPool struct {
	Base string `json:"base"`
	Size int    `json:"size"`
}

// DockerRegistryMirror is a registry that images are pulled through.
type DockerRegistryMirror struct {
	URL      string `json:"url"`
	Insecure bool   `json:"insecure"`
}

// DockerConfigUpdateRequest changes the configuration of the apps service.
// Only the keys that are set are sent, and TrueNAS keeps the others. A null
// pool turns the service off.
type DockerConfigUpdateRequest struct {
	Pool                Nullable[string]       `json:"pool,omitzero"`
	MigrateApplications bool                   `json:"migrate_applications,omitempty"`
	EnableImageUpdates  *bool                  `json:"enable_image_updates,omitempty"`
	AddressPools        []DockerAddressPool    `json:"address_pools,omitzero"`
	CIDRv6              *string                `json:"cidr_v6,omitempty"`
	NVIDIA              *bool                  `json:"nvidia,omitempty"`
	RegistryMirrors     []DockerRegistryMirror `json:"registry_mirrors,omitzero"`

	// Filled by the client from RegistryMirrors for a server before 27.0.
	SecureRegistryMirrors   []string `json:"secure_registry_mirrors,omitzero"`
	InsecureRegistryMirrors []string `json:"insecure_registry_mirrors,omitzero"`
}
