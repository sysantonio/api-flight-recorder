// Package flightrecorder compares local HTTP handlers using synthetic test cases.
// It never sends requests. Handlers themselves must be isolated from real services.
package flightrecorder

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const bodyLimit = 64 << 10

var (
	staticPath = regexp.MustCompile(`^/[a-z]+([/-][a-z]+)*$`)
	fieldName  = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	sensitive  = regexp.MustCompile(`(^|_)(id|uuid|identifier|key|token|secret|password|auth|authorization|cookie|email|phone|session|signature)($|_)`)
)

// Route describes one synthetic endpoint. With empty allowlists only status is recorded.
type Route struct {
	Method         string
	Path           string
	RequestFields  []string
	ResponseFields []string
}

// Recorder is immutable and can be shared between tests.
type Recorder struct {
	route  Route
	policy string
}

// New copies and validates the route. No wildcard routes or full URLs are accepted.
func New(route Route) (*Recorder, error) {
	switch route.Method {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
	default:
		return nil, errors.New("expected an explicit supported HTTP method")
	}
	if len(route.Path) > 128 || !staticPath.MatchString(route.Path) {
		return nil, errors.New("expected a static lowercase route")
	}
	for _, list := range []*[]string{&route.RequestFields, &route.ResponseFields} {
		fields := slices.Clone(*list)
		slices.Sort(fields)
		for i, name := range fields {
			if len(name) > 64 || !fieldName.MatchString(name) || sensitive.MatchString(name) {
				return nil, errors.New("unsafe field name")
			}
			if i > 0 && fields[i-1] == name {
				return nil, errors.New("duplicate field name")
			}
		}
		*list = fields
	}
	parts := []string{route.Method, route.Path, strings.Join(route.RequestFields, ","), strings.Join(route.ResponseFields, ",")}
	digest := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return &Recorder{route: route, policy: fmt.Sprintf("%x", digest)}, nil
}

type restoredBody struct {
	io.Reader
	io.Closer
}

// Capture invokes h once with the original synthetic request. If a selected
// input exceeds the limit, h still receives its entire body before Capture
// returns an error. The caller owns the original body's Close.
func (r *Recorder) Capture(h http.Handler, req *http.Request) (Fixture, error) {
	if r.policy == "" || h == nil || req == nil || req.URL == nil || req.Method != r.route.Method ||
		req.URL.Path != r.route.Path || req.URL.IsAbs() || req.URL.Host != "" ||
		req.URL.RawPath != "" || req.URL.ForceQuery || req.URL.RawQuery != "" || req.URL.Fragment != "" {
		return Fixture{}, errors.New("expected a local request matching the configured route")
	}

	var prefix []byte
	if req.Body != nil && len(r.route.RequestFields) > 0 {
		var err error
		prefix, err = io.ReadAll(io.LimitReader(req.Body, bodyLimit+1))
		req.Body = restoredBody{io.MultiReader(bytes.NewReader(prefix), req.Body), req.Body}
		if err != nil {
			return Fixture{}, errors.New("cannot read request body")
		}
	}

	status, output, err := r.invoke(h, req)
	if err != nil {
		return Fixture{}, err
	}
	input, err := project(prefix, r.route.RequestFields)
	if err != nil {
		return Fixture{}, err
	}
	return Fixture{record{1, r.policy, input, status, output}}, nil
}

// Change holds JSON literals. The unquoted marker <missing> denotes an absent field.
type Change struct {
	Field  string
	Before string
	After  string
}

// Replay builds a fresh in-memory request. The status change comes first,
// followed by selected response fields in lexical order.
func (r *Recorder) Replay(h http.Handler, f Fixture) ([]Change, error) {
	if r.policy == "" || h == nil || f.data.Policy != r.policy {
		return nil, errors.New("missing handler or incompatible fixture")
	}
	var body io.Reader
	if len(r.route.RequestFields) > 0 {
		raw, err := json.Marshal(f.data.Request)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(r.route.Method, r.route.Path, body)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	status, output, err := r.invoke(h, req)
	var changes []Change
	if status != f.data.Status {
		changes = append(changes, Change{"status", strconv.Itoa(f.data.Status), strconv.Itoa(status)})
	}
	if err != nil {
		return changes, err
	}
	for _, name := range r.route.ResponseFields {
		before, after := literal(f.data.Response, name), literal(output, name)
		if before != after {
			changes = append(changes, Change{"response." + name, before, after})
		}
	}
	return changes, nil
}

func literal(fields map[string]any, name string) string {
	value, ok := fields[name]
	if !ok {
		return "<missing>"
	}
	raw, _ := json.Marshal(value) // The projector accepts only JSON scalars.
	return string(raw)
}

// Keep only a bounded prefix, including when handlers use io.WriteString.
type response struct {
	recorder *httptest.ResponseRecorder
	body     []byte
}

func (w *response) Header() http.Header  { return w.recorder.Header() }
func (w *response) WriteHeader(code int) { w.recorder.WriteHeader(code) }

func (w *response) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	keep := min(len(p), bodyLimit+1-len(w.body))
	w.body = append(w.body, p[:keep]...)
	return len(p), nil
}

func (r *Recorder) invoke(h http.Handler, req *http.Request) (int, map[string]any, error) {
	w := &response{recorder: httptest.NewRecorder()}
	h.ServeHTTP(w, req)
	if w.recorder.Code < 100 || w.recorder.Code > 599 {
		return 0, nil, errors.New("invalid HTTP status")
	}
	out, err := project(w.body, r.route.ResponseFields)
	return w.recorder.Code, out, err
}
