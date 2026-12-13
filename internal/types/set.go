package types

import (
	"encoding/json"
	"fmt"
)

// Set is a list that the TrueNAS API declares as a set. TrueNAS writes it as
// {"$set": [...]}, in no particular order, and refuses a plain list for it.
type Set []string

// MarshalJSON writes the $set object.
func (s Set) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string][]string{"$set": append([]string{}, s...)})
}

// UnmarshalJSON reads the $set object, and null as a nil set.
func (s *Set) UnmarshalJSON(data []byte) error {
	var object map[string][]string
	if err := json.Unmarshal(data, &object); err != nil {
		return err
	}
	items, ok := object["$set"]
	if object != nil && !ok {
		return fmt.Errorf("%s has no $set", data)
	}
	*s = items
	return nil
}
