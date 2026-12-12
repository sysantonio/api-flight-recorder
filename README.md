# API Flight Recorder

Turn a synthetic HTTP request into a small, reviewable regression fixture for a Go handler. Pin a behavior before a refactor, then replay the same case against the replacement in your test suite.

A shipping quote for three units used to cost 450 cents. After a pricing change it costs 525. The [example](cmd/example/main.go) reports the changed field even when internal trace IDs differ.

```text
baseline: unchanged
response.cents: 450 -> 525
```

**Go 1.24+ · Standard library · In-process handlers only**

## Try it

```sh
git clone https://github.com/sysantonio/api-flight-recorder.git
cd api-flight-recorder
go run ./cmd/example
go test -race ./...
```

The example prints the [fixture](testdata/quote.json) and the comparison. You can run it offline after cloning. It uses `httptest` without opening a listening socket or sending HTTP requests.

## Add a case to your project

```sh
go get github.com/sysantonio/api-flight-recorder@main
```

Keep the revision selected in `go.mod`. Import the package as `flight`. The following helper assumes `before` and `after` are local handlers wired to deterministic fakes.

```go
import (
    "net/http"
    "net/http/httptest"
    "strings"
    "testing"

    flight "github.com/sysantonio/api-flight-recorder"
)

func checkQuote(t *testing.T, before, after http.Handler) {
    t.Helper()
    rec, err := flight.New(flight.Route{
        Method:         "POST",
        Path:           "/shipping/quote",
        RequestFields:  []string{"weight"},
        ResponseFields: []string{"cents"},
    })
    if err != nil {
        t.Fatal(err)
    }

    req := httptest.NewRequest("POST", "/shipping/quote",
        strings.NewReader(`{"weight":3,"customer_id":42}`))
    fixture, err := rec.Capture(before, req)
    if err != nil {
        t.Fatal(err)
    }

    for _, h := range []http.Handler{before, after} {
        changes, err := rec.Replay(h, fixture)
        if err != nil {
            t.Fatal(err)
        }
        if len(changes) != 0 {
            t.Fatalf("quote drift: %+v", changes)
        }
    }
}
```

Replay the original handler first. If the selected fields do not reproduce the baseline, inspect the handler's dependencies before attributing a difference to the refactor.

## Keep the baseline after deleting the old handler

1. Capture once with the old code. Use `rec.Save(writer, fixture)` to write JSON to a new file under `testdata/`. Review the file before committing it.
2. In a regression test, open that file and call `rec.Load(reader)` with the same route configuration. Pass the result to `rec.Replay(currentHandler, fixture)`. [TestSavedQuote](recorder_test.go) loads a checked-in example.
3. Compare the returned changes. Status comes first and response fields follow in lexical order. Missing fields and JSON `null` are distinct. Renew a baseline only after reviewing the behavior change.

## What gets retained

| Input | Fixture |
| --- | --- |
| No field selections | HTTP status, version, policy fingerprint and empty objects |
| Selected top-level JSON fields | Only present scalar values, including explicit `null` |
| Headers, cookies, raw URL, unselected fields | Omitted |
| Changed method, path or allowlist on load | Rejected as a different policy |

Use synthetic data only. A selected string can contain anything, including a secret. The library has no way to determine which values are safe. Your handlers still run their own code, so replace external clients, databases and clocks with test doubles.

The [design notes](docs/design.md) cover the 64 KiB projection limit, route restrictions and cases that need other tests.
