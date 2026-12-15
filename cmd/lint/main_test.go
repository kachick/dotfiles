//go:build linux

package main

import (
	"errors"
	"testing"
	"time"
)

func TestRunZizmor(t *testing.T) {
	requestFailure := "'known-vulnerable-actions' audit failed\nerror sending request for url (https://api.github.com/advisories?ecosystem=actions)"
	failure := errors.New("exit status 1")
	tests := []struct {
		name        string
		outputs     []string
		errors      []error
		wantCalls   int
		wantFailure bool
	}{
		{name: "success", errors: []error{nil}, wantCalls: 1},
		{name: "retry succeeds", outputs: []string{requestFailure, ""}, errors: []error{failure, nil}, wantCalls: 2},
		{name: "retry exhausted", outputs: []string{requestFailure, requestFailure, requestFailure}, errors: []error{failure, failure, failure}, wantCalls: 3, wantFailure: true},
		{name: "finding fails immediately", outputs: []string{"known-vulnerable-actions: vulnerable action"}, errors: []error{failure}, wantCalls: 1, wantFailure: true},
		{name: "other request fails immediately", outputs: []string{"error sending request for url (https://api.github.com/advisories?ecosystem=actions)"}, errors: []error{failure}, wantCalls: 1, wantFailure: true},
		{name: "retry then finding fails", outputs: []string{requestFailure, "vulnerable action"}, errors: []error{failure, failure}, wantCalls: 2, wantFailure: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			var sleeps []time.Duration
			err := runZizmor(func() ([]byte, error) {
				i := calls
				calls++
				var output string
				if i < len(tt.outputs) {
					output = tt.outputs[i]
				}
				return []byte(output), tt.errors[i]
			}, func(delay time.Duration) {
				sleeps = append(sleeps, delay)
			})
			if (err != nil) != tt.wantFailure {
				t.Errorf("error = %v, want failure %v", err, tt.wantFailure)
			}
			if calls != tt.wantCalls {
				t.Errorf("calls = %d, want %d", calls, tt.wantCalls)
			}
			if len(sleeps) != calls-1 {
				t.Errorf("sleep count = %d, want %d", len(sleeps), calls-1)
			}
		})
	}
}
