package flightrecorder

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
)

func newRecorder(t *testing.T, in, out []string) *Recorder {
	t.Helper()
	rec, err := New(Route{"POST", "/quote", in, out})
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func request(body string) *http.Request {
	return httptest.NewRequest("POST", "/quote", strings.NewReader(body))
}

func reply(code int, body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Set-Cookie", "session=internal")
		w.WriteHeader(code)
		io.WriteString(w, body)
	})
}

func TestProjectionAndOfflineRoundTrip(t *testing.T) {
	fields := []string{"weight"}
	rec := newRecorder(t, fields, []string{"cents"})
	fields[0] = "customer_id" // Mutating the caller's policy must have no effect.
	raw := `{"weight":9007199254740993,"customer_id":"synthetic-user","private":{"secret":"internal"}}`
	req := request(raw)
	req.Header.Set("Authorization", "Bearer synthetic")
	req.Header.Set("Cookie", "session=private")
	before := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, err := io.ReadAll(req.Body)
		if err != nil || string(b) != raw || req.Header.Get("Cookie") != "session=private" {
			t.Fatal("capture changed the original request")
		}
		reply(201, `{"cents":450,"trace_id":"private"}`).ServeHTTP(w, req)
	})
	f, err := rec.Capture(before, req)
	if err != nil {
		t.Fatal(err)
	}
	var saved bytes.Buffer
	if err := rec.Save(&saved, f); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"/quote", "session", "internal", "private", "synthetic", "Bearer", "_id", "secret"} {
		if strings.Contains(saved.String(), forbidden) {
			t.Fatalf("unexpected fixture content: %s", forbidden)
		}
	}
	loaded, err := rec.Load(bytes.NewReader(saved.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	var second bytes.Buffer
	if err := rec.Save(&second, loaded); err != nil || !bytes.Equal(saved.Bytes(), second.Bytes()) {
		t.Fatal("save/load/save changed bytes")
	}
	after := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, err := io.ReadAll(req.Body)
		if err != nil || string(b) != `{"weight":9007199254740993}` || len(req.Header) != 1 ||
			req.Header.Get("Content-Type") != "application/json" {
			t.Fatal("replay did not isolate the selected input")
		}
		reply(201, `{"cents":450,"trace_id":"changed"}`).ServeHTTP(w, req)
	})
	changes, err := rec.Replay(after, loaded)
	if err != nil || len(changes) > 0 {
		t.Fatalf("unexpected drift: %v %v", changes, err)
	}
}

func TestDiffOrderAndMissingValues(t *testing.T) {
	rec := newRecorder(t, nil, []string{"z", "a", "b"})
	f, err := rec.Capture(reply(200, `{"a":null,"z":4}`), request(""))
	if err != nil {
		t.Fatal(err)
	}
	got, err := rec.Replay(reply(409, `{"b":false,"z":5}`), f)
	want := []Change{
		{"status", "200", "409"},
		{"response.a", "null", "<missing>"},
		{"response.b", "<missing>", "false"},
		{"response.z", "4", "5"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestClosedDefaultsAndExactRoute(t *testing.T) {
	rec := newRecorder(t, nil, nil)
	f, err := rec.Capture(reply(200, "private"), request("private"))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := rec.Save(&buf, f); err != nil || strings.Contains(buf.String(), "private") {
		t.Fatal("status-only mode retained content")
	}
	for _, target := range []string{"/quote/123", "/quote?x=123", "/%71uote", "https://example.invalid/quote"} {
		h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("unexpected call") })
		if _, err := rec.Capture(h, httptest.NewRequest("POST", target, nil)); err == nil {
			t.Fatal("accepted nonmatching route")
		}
	}
	if _, err := rec.Capture(reply(200, ""), httptest.NewRequest("GET", "/quote", nil)); err == nil {
		t.Fatal("accepted nonmatching method")
	}
	for _, name := range []string{"id", "card_id", "access_token", "auth", "password", "cookie", "api_key", "userId", "data.*"} {
		if _, err := New(Route{"POST", "/quote", []string{name}, nil}); err == nil {
			t.Fatalf("accepted %q", name)
		}
	}
}

func TestOversizeCapturePreservesBody(t *testing.T) {
	rec := newRecorder(t, []string{"weight"}, nil)
	input := strings.Repeat("x", bodyLimit*3)
	called := false
	h := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		called = true
		got, err := io.ReadAll(req.Body)
		if err != nil || string(got) != input {
			t.Fatal("handler received truncated body")
		}
	})
	if _, err := rec.Capture(h, request(input)); err == nil || !called {
		t.Fatal("expected a failed capture after complete handler delivery")
	}
	rec = newRecorder(t, nil, []string{"weight"})
	if _, err := rec.Capture(reply(200, input), request("")); err == nil {
		t.Fatal("accepted oversized response")
	}
}

func TestRejectUnreviewedShapes(t *testing.T) {
	rec := newRecorder(t, []string{"weight"}, nil)
	for _, raw := range []string{
		`{"weight":{"key":"private"}}`, `{"weight":[1]}`, `{"weight":1,"weight":2}`, `[]`, `{}{}`, `{"broken"`,
	} {
		if _, err := rec.Capture(reply(200, ""), request(raw)); err == nil {
			t.Fatal("accepted malformed or non-scalar input")
		}
	}
	f, err := rec.Capture(reply(200, ""), request(`{"weight":3}`))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := rec.Save(&b, f); err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(b.String(), `"weight"`, `"secret"`, 1)
	if _, err := rec.Load(strings.NewReader(tampered)); err == nil {
		t.Fatal("loaded unexpected field")
	}
	if _, err := newRecorder(t, nil, nil).Load(&b); err == nil {
		t.Fatal("loaded a fixture from another policy")
	}
}

func TestSharedRecorder(t *testing.T) {
	rec := newRecorder(t, []string{"n"}, []string{"n"})
	echo := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		io.Copy(w, req.Body)
	})
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f, err := rec.Capture(echo, request(fmt.Sprintf(`{"n":%d}`, i)))
			if err != nil {
				t.Error(err)
				return
			}
			if changes, err := rec.Replay(echo, f); err != nil || len(changes) != 0 {
				t.Errorf("case %d: %v %v", i, changes, err)
			}
		}()
	}
	wg.Wait()
}

func TestSavedQuote(t *testing.T) {
	rec, err := New(Route{"POST", "/shipping/quote", []string{"weight"}, []string{"cents"}})
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open("testdata/quote.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	f, err := rec.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := rec.Replay(reply(200, `{"cents":525}`), f)
	if err != nil || !slices.Equal(changes, []Change{{"response.cents", "450", "525"}}) {
		t.Fatalf("unexpected changes %v, %v", changes, err)
	}
}

func TestLoadRejectsAmbiguousFixtureKeys(t *testing.T) {
	rec := newRecorder(t, []string{"weight"}, []string{"cents"})
	f, err := rec.Capture(reply(200, `{"cents":450}`), request(`{"weight":3}`))
	if err != nil {
		t.Fatal(err)
	}
	var saved bytes.Buffer
	if err := rec.Save(&saved, f); err != nil {
		t.Fatal(err)
	}
	raw := saved.String()
	for _, tc := range []struct {
		name, from, to string
	}{
		{"duplicate status", `"status": 200`, `"status": 200, "status": 201`},
		{"escaped duplicate", `"status": 200`, `"status": 200, "st\u0061tus": 201`},
		{"case alias", `"status": 200`, `"Status": 200`},
		{"case duplicate", `"status": 200`, `"status": 200, "STATUS": 201`},
		{"duplicate request", `"request": {`, `"request": {}, "request": {`},
		{"duplicate selected input", `"weight": 3`, `"weight": 3, "weight": 4`},
		{"duplicate selected output", `"cents": 450`, `"cents": 450, "cents": 451`},
		{"nested selection", `"weight": 3`, `"weight": {"nested": null}`},
		{"unknown root", `"status": 200`, `"status": 200, "extra": null`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := strings.Replace(raw, tc.from, tc.to, 1)
			if candidate == raw {
				t.Fatal("invalid fixture test")
			}
			if _, err := rec.Load(strings.NewReader(candidate)); err == nil {
				t.Fatal("accepted ambiguous or unsupported fixture")
			}
		})
	}
	if _, err := rec.Load(strings.NewReader(raw)); err != nil {
		t.Fatal("rejected valid fixture", err)
	}
}
