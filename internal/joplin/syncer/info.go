package syncer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/biomassa/pasaran/internal/joplin/e2ee"
)

// SupportedAppMinVersion is the highest appMinVersion of a sync target that
// this program can sync with: it keeps every field of Joplin 3.7 items.
const SupportedAppMinVersion = "3.7.0"

// SupportedVersion is the only sync target version this program handles.
const SupportedVersion = 3

// Info is info.json, with its keys kept in order. Unknown keys are kept as
// they are when the file is written back.
type Info struct {
	keys []string
	vals map[string]json.RawMessage
}

// ParseInfo reads info.json.
func ParseInfo(raw []byte) (*Info, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, errors.New("syncer: info.json is not a JSON object")
	}
	in := &Info{vals: map[string]json.RawMessage{}}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("syncer: invalid info.json: %w", err)
		}
		k, _ := tok.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, fmt.Errorf("syncer: invalid info.json: %w", err)
		}
		if _, dup := in.vals[k]; !dup {
			in.keys = append(in.keys, k)
		}
		in.vals[k] = v
	}
	return in, nil
}

// NewInfo returns the info.json of a new, empty version 3 target, with the
// keys in Joplin's order.
func NewInfo() *Info {
	in := &Info{vals: map[string]json.RawMessage{}}
	in.set("version", 3)
	in.set("e2ee", wrapped{Value: false})
	in.set("activeMasterKeyId", wrapped{Value: ""})
	in.set("masterKeys", []any{})
	in.set("noteLockKey", nil)
	in.set("syncMigrationId", "")
	in.set("ppk", wrapped{Value: nil})
	in.set("appMinVersion", SupportedAppMinVersion)
	in.set("revisionServiceEnabled", wrapped{Value: true})
	in.set("revisionServiceTtlDays", wrapped{Value: 90})
	return in
}

type wrapped struct {
	Value       any   `json:"value"`
	UpdatedTime int64 `json:"updatedTime"`
}

func (in *Info) set(k string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	if _, ok := in.vals[k]; !ok {
		in.keys = append(in.keys, k)
	}
	in.vals[k] = raw
}

// Bytes writes info.json the way Joplin does: tab indented.
func (in *Info) Bytes() []byte {
	var buf bytes.Buffer
	buf.WriteString("{")
	for i, k := range in.keys {
		if i > 0 {
			buf.WriteString(",")
		}
		kb, _ := json.Marshal(k)
		buf.WriteString("\n")
		buf.Write(kb)
		buf.WriteString(":")
		buf.Write(in.vals[k])
	}
	buf.WriteString("\n}")
	var out bytes.Buffer
	if err := json.Indent(&out, buf.Bytes(), "", "\t"); err != nil {
		panic(err)
	}
	return out.Bytes()
}

// Version returns the sync target version (0 if missing).
func (in *Info) Version() int {
	var v int
	json.Unmarshal(in.vals["version"], &v)
	return v
}

// AppMinVersion returns appMinVersion ("0.0.0" if missing).
func (in *Info) AppMinVersion() string {
	var v string
	if json.Unmarshal(in.vals["appMinVersion"], &v) != nil || v == "" {
		return "0.0.0"
	}
	return v
}

func (in *Info) wrappedValue(k string, v any) int64 {
	var w struct {
		Value       json.RawMessage `json:"value"`
		UpdatedTime int64           `json:"updatedTime"`
	}
	if json.Unmarshal(in.vals[k], &w) != nil {
		return 0
	}
	json.Unmarshal(w.Value, v)
	return w.UpdatedTime
}

// E2EE reports whether end-to-end encryption is on.
func (in *Info) E2EE() bool {
	var v bool
	in.wrappedValue("e2ee", &v)
	return v
}

// ActiveMasterKeyID returns the id of the active master key.
func (in *Info) ActiveMasterKeyID() string {
	var v string
	in.wrappedValue("activeMasterKeyId", &v)
	return v
}

// MasterKeys returns the master keys.
func (in *Info) MasterKeys() []e2ee.MasterKey {
	var v []e2ee.MasterKey
	json.Unmarshal(in.vals["masterKeys"], &v)
	return v
}

// HasNoteLockKey reports whether the target uses Joplin's note lock.
func (in *Info) HasNoteLockKey() bool {
	raw := bytes.TrimSpace(in.vals["noteLockKey"])
	return len(raw) > 0 && string(raw) != "null"
}

// AddMasterKey adds a new master key, makes it active and turns E2EE on.
// Unknown fields of the existing keys are kept.
func (in *Info) AddMasterKey(mk e2ee.MasterKey, now int64) error {
	var keys []json.RawMessage
	if raw, ok := in.vals["masterKeys"]; ok {
		if err := json.Unmarshal(raw, &keys); err != nil {
			return fmt.Errorf("syncer: invalid masterKeys: %w", err)
		}
	}
	entry := map[string]any{
		"id": mk.ID, "created_time": mk.CreatedTime, "updated_time": mk.UpdatedTime,
		"source_application": mk.SourceApplication, "encryption_method": mk.EncryptionMethod,
		"checksum": mk.Checksum, "content": mk.Content, "hasBeenUsed": true,
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	keys = append(keys, raw)
	in.set("masterKeys", keys)
	in.set("activeMasterKeyId", wrapped{Value: mk.ID, UpdatedTime: now})
	in.set("e2ee", wrapped{Value: true, UpdatedTime: now})
	return nil
}

// CompareVersions compares dotted version strings numerically.
func CompareVersions(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// CheckCanSync returns an error if this program must not sync with the
// target described by in.
func (in *Info) CheckCanSync() error {
	if v := in.Version(); v != SupportedVersion {
		return fmt.Errorf("%w: the sync folder has version %d, this program supports version %d", ErrIncompatible, v, SupportedVersion)
	}
	if v := in.AppMinVersion(); CompareVersions(v, SupportedAppMinVersion) > 0 {
		return fmt.Errorf("%w: the sync folder needs Joplin %s or later, this program supports %s", ErrIncompatible, v, SupportedAppMinVersion)
	}
	return nil
}
