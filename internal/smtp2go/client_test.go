package smtp2go

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewClientValidation(t *testing.T) {
	tests := []struct {
		name    string
		apiURL  string
		apiKey  string
		wantErr bool
	}{
		{name: "default url", apiURL: "", apiKey: "key-1", wantErr: false},
		{name: "https url", apiURL: "https://api.smtp2go.com/v3/", apiKey: "key-1", wantErr: false},
		{
			name:    "http localhost",
			apiURL:  "http://localhost:8080/v3",
			apiKey:  "key-1",
			wantErr: false,
		},
		{
			name:    "http ipv4 loopback",
			apiURL:  "http://127.0.0.1:8080/v3",
			apiKey:  "key-1",
			wantErr: false,
		},
		{
			name:    "http ipv6 loopback",
			apiURL:  "http://[::1]:8080/v3",
			apiKey:  "key-1",
			wantErr: false,
		},
		{
			name:    "http remote rejected",
			apiURL:  "http://api.smtp2go.com/v3",
			apiKey:  "key-1",
			wantErr: true,
		},
		{name: "missing host rejected", apiURL: "https:///v3", apiKey: "key-1", wantErr: true},
		{name: "ftp scheme rejected", apiURL: "ftp://localhost/v3", apiKey: "key-1", wantErr: true},
		{
			name:    "empty api key rejected",
			apiURL:  "https://api.smtp2go.com/v3",
			apiKey:  "",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(
			tc.name,
			func(t *testing.T) {
				client, err := NewClient(tc.apiURL, tc.apiKey)
				if tc.wantErr {
					if err == nil {
						t.Fatalf("expected error for url=%q key=%q, got nil", tc.apiURL, tc.apiKey)
					}

					return
				}

				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}

				if client == nil {
					t.Fatal("expected non-nil client")
				}
			},
		)
	}
}

func TestClientDisablesRedirects(t *testing.T) {
	targetHit := false
	target := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			targetHit = true
			w.WriteHeader(http.StatusOK)
		}),
	)
	defer target.Close()

	redirectServer := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/users/smtp/view", http.StatusFound)
		}),
	)
	defer redirectServer.Close()

	client, err := NewClient(redirectServer.URL, "alpha")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	_, _, err = client.ViewUser(context.Background(), "relay-user")
	if err == nil {
		t.Fatal("expected error on redirect response")
	}

	if targetHit {
		t.Fatal("redirect target received a request; redirects must stay disabled")
	}
}

func TestClientUserOperations(t *testing.T) {
	const testKey = "alpha"

	var lastPath string
	var lastHeader string
	var lastPayload map[string]any

	server := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			lastPath = r.URL.Path
			lastHeader = r.Header.Get(keyHeader)

			raw, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}

			lastPayload = make(map[string]any)
			if err := json.Unmarshal(raw, &lastPayload); err != nil {
				t.Fatalf("decode request body: %v", err)
			}

			w.Header().Set("Content-Type", jsonMediaType)

			switch r.URL.Path {
			case addUserPath, editUserPath, removeUserPath:
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"data":{"succeeded":1}}`))
			case viewUserPath:
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(
					[]byte(
						`{"data":{"results":[{"username":"relay-1","email_` +
							`password":"hidden","description":"host relay","status":"allowed"}]}}`,
					),
				)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}),
	)
	defer server.Close()

	client, err := NewClient(server.URL, testKey)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	ctx := context.Background()

	if err := client.AddUser(ctx, "relay-1", "bravo", "host relay"); err != nil {
		t.Fatalf("AddUser: %v", err)
	}

	if lastPath != addUserPath || lastHeader != testKey {
		t.Fatalf("unexpected AddUser path=%q header=%q", lastPath, lastHeader)
	}

	if lastPayload["username"] != "relay-1" || lastPayload["email_password"] != "bravo" ||
		lastPayload["description"] != "host relay" || lastPayload["status"] != StatusAllowed {
		t.Fatalf("unexpected AddUser payload: %+v", lastPayload)
	}

	if err := client.EditUser(
		ctx,
		"relay-1",
		"charlie",
		"updated relay",
		StatusAllowed,
	); err != nil {
		t.Fatalf("EditUser: %v", err)
	}

	if lastPath != editUserPath || lastPayload["email_password"] != "charlie" ||
		lastPayload["description"] != "updated relay" {
		t.Fatalf("unexpected EditUser payload: %+v", lastPayload)
	}

	user, found, err := client.ViewUser(ctx, "relay-1")
	if err != nil {
		t.Fatalf("ViewUser: %v", err)
	}

	if !found {
		t.Fatal("expected ViewUser to find relay-1")
	}

	if user.Username != "relay-1" || user.Status != StatusAllowed ||
		user.Description == nil || *user.Description != "host relay" {
		t.Fatalf("unexpected user: %+v", user)
	}

	if err := client.RemoveUser(ctx, "relay-1"); err != nil {
		t.Fatalf("RemoveUser: %v", err)
	}

	if lastPath != removeUserPath || lastPayload["username"] != "relay-1" {
		t.Fatalf("unexpected RemoveUser payload: %+v", lastPayload)
	}
}

func TestViewUserEdgeCases(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantFound bool
		wantErr   bool
	}{
		{
			name:      "empty results means absent",
			body:      `{"data":{"results":[]}}`,
			wantFound: false,
			wantErr:   false,
		},
		{
			name:      "missing results field fails",
			body:      `{"data":{}}`,
			wantFound: false,
			wantErr:   true,
		},
		{
			name:      "unmatched results fails",
			body:      `{"data":{"results":[{"username":"other","status":"allowed"}]}}`,
			wantFound: false,
			wantErr:   true,
		},
		{
			name:      "invalid json omits body secret",
			body:      `{"data":{"results":[{"email_` + `password":"delta"`,
			wantFound: false,
			wantErr:   true,
		},
	}

	for _, tc := range tests {
		t.Run(
			tc.name,
			func(t *testing.T) {
				server := httptest.NewServer(
					http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						w.WriteHeader(http.StatusOK)
						_, _ = w.Write([]byte(tc.body))
					}),
				)
				defer server.Close()

				client, err := NewClient(server.URL, "alpha")
				if err != nil {
					t.Fatalf("NewClient: %v", err)
				}

				_, found, err := client.ViewUser(context.Background(), "relay-1")
				if tc.wantErr {
					if err == nil {
						t.Fatal("expected error, got nil")
					}

					if strings.Contains(err.Error(), "delta") {
						t.Fatalf("error leaked password from malformed JSON: %v", err)
					}

					return
				}

				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}

				if found != tc.wantFound {
					t.Fatalf("found = %v, want %v", found, tc.wantFound)
				}
			},
		)
	}
}

func TestRemoveUserAbsentHandling(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr bool
	}{
		{
			name:    "404 treated as absent",
			status:  http.StatusNotFound,
			body:    `{"data":{"error":"not found"}}`,
			wantErr: false,
		},
		{
			name:    "400 does not exist treated as absent",
			status:  http.StatusBadRequest,
			body:    `{"data":{"error":"SMTP user does not exist"}}`,
			wantErr: false,
		},
		{
			name:    "401 unauthorized fails",
			status:  http.StatusUnauthorized,
			body:    `{"data":{"error":"invalid api key"}}`,
			wantErr: true,
		},
		{
			name:    "500 internal error fails",
			status:  http.StatusInternalServerError,
			body:    `{"data":{"error":"server failure"}}`,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(
			tc.name,
			func(t *testing.T) {
				server := httptest.NewServer(
					http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						w.WriteHeader(tc.status)
						_, _ = w.Write([]byte(tc.body))
					}),
				)
				defer server.Close()

				client, err := NewClient(server.URL, "alpha")
				if err != nil {
					t.Fatalf("NewClient: %v", err)
				}

				err = client.RemoveUser(context.Background(), "relay-1")
				if tc.wantErr && err == nil {
					t.Fatal("expected error, got nil")
				}

				if !tc.wantErr && err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			},
		)
	}
}

func TestClientRedactsSecretsInErrors(t *testing.T) {
	const sampleKey = "alpha"
	const samplePass = "bravo"

	server := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write(
				[]byte(
					`{"data":{"error":"rejected key ` + sampleKey + ` and password ` + samplePass + `"}}`,
				),
			)
		}),
	)
	defer server.Close()

	client, err := NewClient(server.URL, sampleKey)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	err = client.AddUser(context.Background(), "relay-1", samplePass, "desc")
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	msg := err.Error()
	if strings.Contains(msg, sampleKey) {
		t.Fatalf("error leaked API key: %s", msg)
	}

	if strings.Contains(msg, samplePass) {
		t.Fatalf("error leaked password: %s", msg)
	}

	if !strings.Contains(msg, redactedSecret) {
		t.Fatalf("expected redacted marker in error: %s", msg)
	}
}
