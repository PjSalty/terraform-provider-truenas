package types

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

// TrueNAS takes a list of actions or the bare string "ALL", and refuses a
// list that has ALL in it.
func TestS3AuditMask(t *testing.T) {
	for name, tc := range map[string]struct {
		mask S3AuditMask
		wire string
	}{
		"every action": {S3AuditMask{S3AuditAll}, `"ALL"`},
		"two actions":  {S3AuditMask{"GetObject", "PutObject"}, `["GetObject","PutObject"]`},
		"no action":    {S3AuditMask{}, `[]`},
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := json.Marshal(tc.mask)
			if err != nil || string(raw) != tc.wire {
				t.Fatalf("marshal = %s (%v), want %s", raw, err, tc.wire)
			}
			var got S3AuditMask
			if err := json.Unmarshal([]byte(tc.wire), &got); err != nil || !slices.Equal(got, tc.mask) {
				t.Errorf("unmarshal = %v (%v), want %v", got, err, tc.mask)
			}
		})
	}

	var bad S3AuditMask
	if err := json.Unmarshal([]byte(`{"a":1}`), &bad); err == nil {
		t.Errorf("an object decoded to %v", bad)
	}
}

// A bucket that follows the service default has a null mask, which is not the
// same as one that audits nothing.
func TestS3Bucket_auditNullIsNotEmpty(t *testing.T) {
	var follows, nothing S3Bucket
	if err := json.Unmarshal([]byte(`{"audit": null}`), &follows); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"audit": []}`), &nothing); err != nil {
		t.Fatal(err)
	}
	if follows.Audit != nil {
		t.Errorf("null decoded to %#v", follows.Audit)
	}
	if nothing.Audit == nil {
		t.Error("an empty list decoded to nil")
	}
}

func TestTimestamp(t *testing.T) {
	at := time.Date(2030, 1, 31, 0, 0, 0, 0, time.FixedZone("", -6*3600))
	raw, err := json.Marshal(Timestamp{at})
	if err != nil || string(raw) != `{"$date":1896069600000}` {
		t.Fatalf("marshal = %s (%v)", raw, err)
	}
	var got Timestamp
	if err := json.Unmarshal(raw, &got); err != nil || !got.Equal(at) || got.Location() != time.UTC {
		t.Errorf("unmarshal = %v (%v), want %v in UTC", got, err, at)
	}
	for _, bad := range []string{`"2030-01-31"`, `{}`, `{"$date": null}`} {
		if err := json.Unmarshal([]byte(bad), &got); err == nil {
			t.Errorf("%s decoded to %v", bad, got)
		}
	}
}
