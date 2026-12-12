// Command example checks a synthetic shipping quote across a pricing change.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"

	flight "github.com/sysantonio/api-flight-recorder"
)

func quote(rate int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var input struct {
			Weight int `json:"weight"`
		}
		if err := json.NewDecoder(req.Body).Decode(&input); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"cents":    input.Weight * rate,
			"trace_id": "synthetic-internal-value",
		})
	})
}

func main() {
	rec, err := flight.New(flight.Route{
		Method:         "POST",
		Path:           "/shipping/quote",
		RequestFields:  []string{"weight"},
		ResponseFields: []string{"cents"},
	})
	check(err)

	req := httptest.NewRequest("POST", "/shipping/quote", strings.NewReader(`{"weight":3,"customer_id":42}`))
	fixture, err := rec.Capture(quote(150), req)
	check(err)
	var saved bytes.Buffer
	check(rec.Save(&saved, fixture))
	fmt.Print(saved.String())

	loaded, err := rec.Load(&saved)
	check(err)

	// Check that the reduced request reproduces the original result first.
	baseline, err := rec.Replay(quote(150), loaded)
	check(err)
	if len(baseline) != 0 {
		log.Fatal("baseline changed after projection")
	}
	fmt.Println("baseline: unchanged")
	changes, err := rec.Replay(quote(175), loaded)
	check(err)
	for _, c := range changes {
		fmt.Printf("%s: %s -> %s\n", c.Field, c.Before, c.After)
	}
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
