package flightrecorder

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"unicode/utf8"
)

const fixtureLimit = 1 << 20

var (
	errBody    = errors.New("expected a bounded JSON object with scalar selections")
	errFixture = errors.New("invalid fixture or incompatible capture policy")
)

// Fixture is opaque so callers cannot accidentally persist raw requests.
type Fixture struct {
	data record
}

type record struct {
	Version  int            `json:"version"`
	Policy   string         `json:"policy"`
	Request  map[string]any `json:"request"`
	Status   int            `json:"status"`
	Response map[string]any `json:"response"`
}

func project(raw []byte, fields []string) (map[string]any, error) {
	values := make(map[string]any)
	if len(fields) == 0 || len(raw) == 0 {
		return values, nil
	}
	if len(raw) > bodyLimit || !utf8.Valid(raw) {
		return nil, errBody
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errBody
	}
	seen := make(map[string]bool)
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok || seen[name] {
			return nil, errBody
		}
		seen[name] = true
		var value any
		if err := dec.Decode(&value); err != nil {
			return nil, errBody
		}
		if slices.Contains(fields, name) {
			values[name] = value
		}
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('}') || dec.Decode(new(any)) != io.EOF {
		return nil, errBody
	}
	if !valid(values, fields) {
		return nil, errBody
	}
	return values, nil
}

func valid(values map[string]any, fields []string) bool {
	if values == nil {
		return false
	}
	for name, value := range values {
		if !slices.Contains(fields, name) {
			return false
		}
		switch value.(type) {
		case nil, bool, string, json.Number:
		default:
			return false
		}
	}
	encoded, err := json.Marshal(values)
	return err == nil && len(encoded) <= bodyLimit
}

// Save writes a versioned, deterministic JSON fixture. It does not close w.
func (r *Recorder) Save(w io.Writer, f Fixture) error {
	if r.policy == "" || f.data.Policy != r.policy {
		return errFixture
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(f.data)
}

// Load checks the policy and revalidates the allowlists before permitting replay.
// Use only reviewed, synthetic fixtures from your own test suite.
func (r *Recorder) Load(rd io.Reader) (Fixture, error) {
	raw, err := io.ReadAll(io.LimitReader(rd, fixtureLimit+1))
	if r.policy == "" || err != nil || len(raw) > fixtureLimit || !utf8.Valid(raw) {
		return Fixture{}, errFixture
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	var data record
	if dec.Decode(&data) != nil || dec.Decode(new(any)) != io.EOF ||
		data.Version != 1 || data.Policy != r.policy || data.Status < 100 || data.Status > 599 ||
		!valid(data.Request, r.route.RequestFields) || !valid(data.Response, r.route.ResponseFields) {
		return Fixture{}, errFixture
	}
	return Fixture{data}, nil
}
