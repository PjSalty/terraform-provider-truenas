package types

import (
	"encoding/json"
	"fmt"
	"time"
)

// The S3 service is new in TrueNAS 27.0. Its API has three namespaces: s3 for
// the service settings, s3.accesskey for the keys clients sign requests with,
// and sharing.s3 for the buckets.

// S3AuditAll is the one entry of an S3AuditMask that audits every action.
const S3AuditAll = "ALL"

// S3AuditMask lists the S3 actions to audit. TrueNAS takes a list of action
// names, or the bare string "ALL" in its place. ALL is kept as a one-entry
// list here, so that a mask has one Go type.
type S3AuditMask []string

// MarshalJSON writes the bare string for ALL and a list for everything else.
func (m S3AuditMask) MarshalJSON() ([]byte, error) {
	if len(m) == 1 && m[0] == S3AuditAll {
		return json.Marshal(S3AuditAll)
	}
	return json.Marshal(append([]string{}, m...))
}

// UnmarshalJSON reads either form, and null as a nil mask.
func (m *S3AuditMask) UnmarshalJSON(data []byte) error {
	var all *string
	if err := json.Unmarshal(data, &all); err == nil {
		*m = nil
		if all != nil {
			*m = S3AuditMask{*all}
		}
		return nil
	}
	var actions []string
	if err := json.Unmarshal(data, &actions); err != nil {
		return fmt.Errorf("S3 audit mask is neither a list nor a string: %w", err)
	}
	*m = actions
	return nil
}

// Timestamp is a point in time the way the TrueNAS API writes one:
// {"$date": <milliseconds since 1970>}.
type Timestamp struct {
	time.Time
}

// MarshalJSON writes the $date object.
func (t Timestamp) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]int64{"$date": t.UnixMilli()})
}

// UnmarshalJSON reads the $date object.
func (t *Timestamp) UnmarshalJSON(data []byte) error {
	var v struct {
		Date *int64 `json:"$date"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return fmt.Errorf("parsing timestamp: %w", err)
	}
	if v.Date == nil {
		return fmt.Errorf("timestamp %s has no $date", data)
	}
	t.Time = time.UnixMilli(*v.Date).UTC()
	return nil
}

// S3Listener is one address the S3 service listens on.
type S3Listener struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
	TLS     bool   `json:"tls"`
}

// S3Grant gives a user, a group or everyone access to a bucket. XID is the uid
// or gid, and nil for EVERYONE. The server adds a name for display to what it
// returns; a request must not carry it, so it is left out here.
type S3Grant struct {
	PrincipalType string `json:"principal_type"`
	XID           *int   `json:"xid"`
	Access        string `json:"access"`
}

// S3Config is the configuration of the S3 service.
type S3Config struct {
	Listeners            []S3Listener `json:"listeners"`
	Servers              int          `json:"servers"`
	Certificate          *int         `json:"certificate"`
	Region               string       `json:"region"`
	LogLevel             string       `json:"log_level"`
	DefaultAudit         S3AuditMask  `json:"default_audit"`
	DefaultAuditOverflow string       `json:"default_audit_overflow"`
	GlobalGrants         []S3Grant    `json:"global_grants"`
	ManagedRootDataset   string       `json:"managed_root_dataset"`
}

// S3ConfigUpdateRequest is the body of s3.update. A field that is not set
// keeps its value on the server; an empty list clears it.
type S3ConfigUpdateRequest struct {
	Listeners            []S3Listener  `json:"listeners,omitzero"`
	Servers              *int          `json:"servers,omitempty"`
	Certificate          Nullable[int] `json:"certificate,omitzero"`
	Region               *string       `json:"region,omitempty"`
	LogLevel             *string       `json:"log_level,omitempty"`
	DefaultAudit         S3AuditMask   `json:"default_audit,omitzero"`
	DefaultAuditOverflow *string       `json:"default_audit_overflow,omitempty"`
	GlobalGrants         []S3Grant     `json:"global_grants,omitzero"`
	ManagedRootDataset   *string       `json:"managed_root_dataset,omitempty"`
}

// S3AccessKey is a key pair for the S3 service. Secret is set only in the
// answer to a create.
type S3AccessKey struct {
	ID            int        `json:"id"`
	Name          string     `json:"name"`
	Username      *string    `json:"username"`
	AccessKey     string     `json:"access_key"`
	Secret        string     `json:"secret"`
	Enabled       bool       `json:"enabled"`
	ExpiresAt     *Timestamp `json:"expires_at"`
	ManageBuckets bool       `json:"manage_buckets"`
	Status        string     `json:"status"`
}

// S3AccessKeyCreateRequest is the body of s3.accesskey.create. TrueNAS
// generates the key id and the secret when they are left out.
type S3AccessKeyCreateRequest struct {
	Name          string     `json:"name"`
	Username      string     `json:"username"`
	AccessKey     *string    `json:"access_key,omitempty"`
	Secret        *string    `json:"secret,omitempty"`
	Enabled       bool       `json:"enabled"`
	ExpiresAt     *Timestamp `json:"expires_at"`
	ManageBuckets bool       `json:"manage_buckets"`
}

// S3AccessKeyUpdateRequest is the body of s3.accesskey.update. The account,
// the key id and the secret cannot be changed. A nil ExpiresAt is sent as
// null, which means the key does not expire.
type S3AccessKeyUpdateRequest struct {
	Name          string     `json:"name"`
	Enabled       bool       `json:"enabled"`
	ExpiresAt     *Timestamp `json:"expires_at"`
	ManageBuckets bool       `json:"manage_buckets"`
}

// S3Bucket is a bucket of the S3 service.
type S3Bucket struct {
	ID                    int         `json:"id"`
	Name                  string      `json:"name"`
	Dataset               string      `json:"dataset"`
	Layout                string      `json:"layout"`
	Enabled               bool        `json:"enabled"`
	Owner                 string      `json:"owner"`
	Grants                []S3Grant   `json:"grants"`
	PermissionsModel      string      `json:"permissions_model"`
	ObjectOwnership       string      `json:"object_ownership"`
	Versioning            string      `json:"versioning"`
	SnapshotVersions      []string    `json:"snapshot_versions"`
	SnapshotVersionsMax   int         `json:"snapshot_versions_max"`
	MultipartETag         string      `json:"multipart_etag"`
	ObjectLock            bool        `json:"object_lock"`
	ObjectLockDefaultMode *string     `json:"object_lock_default_mode"`
	ObjectLockDefaultDays *int        `json:"object_lock_default_days"`
	Audit                 S3AuditMask `json:"audit"`
	AuditOverflow         *string     `json:"audit_overflow"`
}

// S3BucketOptions are the bucket settings that a create and an update share.
// A pointer or list that is not set is left out: the server then applies its
// default on a create and keeps the value on an update. The last four have no
// such state, null is one of their values and is always sent.
type S3BucketOptions struct {
	Name                  string       `json:"name"`
	Enabled               bool         `json:"enabled"`
	Owner                 string       `json:"owner"`
	Grants                []S3Grant    `json:"grants,omitzero"`
	PermissionsModel      *string      `json:"permissions_model,omitempty"`
	ObjectOwnership       *string      `json:"object_ownership,omitempty"`
	Versioning            *string      `json:"versioning,omitempty"`
	SnapshotVersions      *[]string    `json:"snapshot_versions,omitempty"`
	SnapshotVersionsMax   *int         `json:"snapshot_versions_max,omitempty"`
	MultipartETag         *string      `json:"multipart_etag,omitempty"`
	ObjectLock            *bool        `json:"object_lock,omitempty"`
	ObjectLockDefaultMode *string      `json:"object_lock_default_mode"`
	ObjectLockDefaultDays *int         `json:"object_lock_default_days"`
	Audit                 *S3AuditMask `json:"audit"`
	AuditOverflow         *string      `json:"audit_overflow"`
}

// S3BucketCreateRequest is the body of sharing.s3.create. The dataset and the
// layout are fixed once the bucket exists.
type S3BucketCreateRequest struct {
	S3BucketOptions
	Dataset *string `json:"dataset,omitempty"`
	Layout  *string `json:"layout,omitempty"`
}

// S3BucketUpdateRequest is the body of sharing.s3.update.
type S3BucketUpdateRequest struct {
	S3BucketOptions
}
