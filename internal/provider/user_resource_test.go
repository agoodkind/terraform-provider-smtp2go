package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

type fakeSMTPUser struct {
	Username    string `json:"username"`
	AuthValue   string `json:"email_password"`
	Description string `json:"description"`
	Status      string `json:"status"`
}

type fakeSMTP2GOAPI struct {
	mu           sync.Mutex
	expectedKey  string
	users        map[string]*fakeSMTPUser
	addCalls     int
	editCalls    int
	viewCalls    int
	removeCalls  int
	lastEditBody map[string]any
	forceError   string
	forceStatus  int
}

func newFakeSMTP2GOAPI(expectedKey string) *fakeSMTP2GOAPI {
	return &fakeSMTP2GOAPI{
		expectedKey: expectedKey,
		users:       make(map[string]*fakeSMTPUser),
	}
}

func (api *fakeSMTP2GOAPI) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.mu.Lock()
		defer api.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")

		if r.Header.Get("X-Smtp2go-Api-Key") != api.expectedKey {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"data":{"error":"invalid api key"}}`))

			return
		}

		raw, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)

			return
		}

		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			w.WriteHeader(http.StatusBadRequest)

			return
		}

		if api.forceStatus != 0 {
			w.WriteHeader(api.forceStatus)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{"error": api.forceError},
			})

			return
		}

		username, _ := body["username"].(string)

		switch r.URL.Path {
		case "/users/smtp/add":
			api.addCalls++
			if _, exists := api.users[username]; exists {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"data":{"error":"already have smtp user"}}`))

				return
			}

			password, _ := body["email_password"].(string)
			description, _ := body["description"].(string)
			status, _ := body["status"].(string)
			if status == "" {
				status = "allowed"
			}

			api.users[username] = &fakeSMTPUser{
				Username:    username,
				AuthValue:   password,
				Description: description,
				Status:      status,
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"data":{"succeeded":1}}`))

		case "/users/smtp/edit":
			api.editCalls++
			api.lastEditBody = body
			user, exists := api.users[username]
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"data":{"error":"user not found"}}`))

				return
			}

			if pw, ok := body["email_password"].(string); ok && pw != "" {
				user.AuthValue = pw
			}

			if desc, ok := body["description"].(string); ok {
				user.Description = desc
			}

			if status, ok := body["status"].(string); ok && status != "" {
				user.Status = status
			}

			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"data":{"succeeded":1}}`))

		case "/users/smtp/view":
			api.viewCalls++
			results := make([]fakeSMTPUser, 0, 1)
			if user, exists := api.users[username]; exists {
				results = append(results, *user)
			}

			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{"results": results},
			})

		case "/users/smtp/remove":
			api.removeCalls++
			if _, exists := api.users[username]; !exists {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"data":{"error":"user not found"}}`))

				return
			}

			delete(api.users, username)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"data":{"succeeded":1}}`))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func providerConfigType() tftypes.Object {
	return tftypes.Object{
		AttributeTypes: map[string]tftypes.Type{
			"api_key": tftypes.String,
			"api_url": tftypes.String,
		},
	}
}

func configureTestServer(
	t *testing.T,
	apiURL string,
	apiKey string,
) (tfprotov6.ProviderServer, []*tfprotov6.Diagnostic) {
	t.Helper()

	server, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatalf("create provider server: %v", err)
	}

	cfgAttrs := map[string]tftypes.Value{
		"api_key": tftypes.NewValue(tftypes.String, nil),
		"api_url": tftypes.NewValue(tftypes.String, nil),
	}
	if apiKey != "" {
		cfgAttrs["api_key"] = tftypes.NewValue(tftypes.String, apiKey)
	}

	if apiURL != "" {
		cfgAttrs["api_url"] = tftypes.NewValue(tftypes.String, apiURL)
	}

	cfg, err := tfprotov6.NewDynamicValue(
		providerConfigType(),
		tftypes.NewValue(providerConfigType(), cfgAttrs),
	)
	if err != nil {
		t.Fatalf("encode provider config: %v", err)
	}

	resp, err := server.ConfigureProvider(
		context.Background(),
		&tfprotov6.ConfigureProviderRequest{Config: &cfg},
	)
	if err != nil {
		t.Fatalf("configure provider: %v", err)
	}

	return server, resp.Diagnostics
}

func userObjectType() tftypes.Object {
	return tftypes.Object{
		AttributeTypes: map[string]tftypes.Type{
			"id":          tftypes.String,
			"username":    tftypes.String,
			"description": tftypes.String,
			attrWO:        tftypes.String,
			attrWOVersion: tftypes.Number,
			"status":      tftypes.String,
		},
	}
}

func encodeUserValue(t *testing.T, attrs map[string]tftypes.Value) *tfprotov6.DynamicValue {
	t.Helper()

	objType := userObjectType()
	full := make(map[string]tftypes.Value, len(objType.AttributeTypes))

	for name, attrType := range objType.AttributeTypes {
		if val, ok := attrs[name]; ok {
			full[name] = val
		} else {
			full[name] = tftypes.NewValue(attrType, nil)
		}
	}

	encoded, err := tfprotov6.NewDynamicValue(objType, tftypes.NewValue(objType, full))
	if err != nil {
		t.Fatalf("encode user value: %v", err)
	}

	return &encoded
}

func nullUserValue(t *testing.T) *tfprotov6.DynamicValue {
	t.Helper()

	objType := userObjectType()
	encoded, err := tfprotov6.NewDynamicValue(objType, tftypes.NewValue(objType, nil))
	if err != nil {
		t.Fatalf("encode null user value: %v", err)
	}

	return &encoded
}

func decodeUserValue(t *testing.T, dyn *tfprotov6.DynamicValue) map[string]tftypes.Value {
	t.Helper()

	val, err := dyn.Unmarshal(userObjectType())
	if err != nil {
		t.Fatalf("decode user value: %v", err)
	}

	var attrs map[string]tftypes.Value
	if err := val.As(&attrs); err != nil {
		t.Fatalf("extract user attributes: %v", err)
	}

	return attrs
}

func assertNoProtoErrors(t *testing.T, diags []*tfprotov6.Diagnostic) {
	t.Helper()

	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("unexpected error diagnostic: %s: %s", d.Summary, d.Detail)
		}
	}
}

func assertHasProtoError(t *testing.T, diags []*tfprotov6.Diagnostic) string {
	t.Helper()

	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			return d.Summary + ": " + d.Detail
		}
	}

	t.Fatal("expected error diagnostic, got none")

	return ""
}

func assertStringAttr(t *testing.T, attrs map[string]tftypes.Value, key, want string) {
	t.Helper()

	val := attrs[key]
	if val.IsNull() || !val.IsKnown() {
		t.Fatalf("%s is null or unknown, want %q", key, want)
	}

	var got string
	if err := val.As(&got); err != nil {
		t.Fatalf("decode %s: %v", key, err)
	}

	if got != want {
		t.Fatalf("%s = %q, want %q", key, got, want)
	}
}

func assertPasswordWONull(t *testing.T, attrs map[string]tftypes.Value) {
	t.Helper()

	if !attrs[attrWO].IsNull() {
		t.Fatalf("password_wo must be null in state, got %s", attrs[attrWO].String())
	}
}

func TestProviderConfiguration(t *testing.T) {
	t.Setenv(smtp2goEnvironmentName, "")

	_, diags := configureTestServer(t, "http://127.0.0.1:8080", "")
	assertHasProtoError(t, diags)

	_, diags = configureTestServer(t, "http://api.smtp2go.com/v3", "alpha")
	assertHasProtoError(t, diags)

	t.Setenv(smtp2goEnvironmentName, "bravo")
	_, diags = configureTestServer(t, "http://127.0.0.1:8080", "")
	assertNoProtoErrors(t, diags)
}

func TestUserResourceLifecycle(t *testing.T) {
	ctx := context.Background()
	const testKey = "alpha"

	api := newFakeSMTP2GOAPI(testKey)
	httpServer := httptest.NewServer(api.handler())
	defer httpServer.Close()

	server, diags := configureTestServer(t, httpServer.URL, testKey)
	assertNoProtoErrors(t, diags)

	cfgV1 := encodeUserValue(
		t,
		map[string]tftypes.Value{
			"username":    tftypes.NewValue(tftypes.String, "host-relay-1"),
			"description": tftypes.NewValue(tftypes.String, "initial relay"),
			attrWO:        tftypes.NewValue(tftypes.String, "first"),
			attrWOVersion: tftypes.NewValue(tftypes.Number, 1),
		},
	)

	// Step 1: Plan create.
	planCreate, err := server.PlanResourceChange(
		ctx,
		&tfprotov6.PlanResourceChangeRequest{
			TypeName:   "smtp2go_user",
			PriorState: nullUserValue(t),
			ProposedNewState: encodeUserValue(
				t,
				map[string]tftypes.Value{
					"id":          tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
					"username":    tftypes.NewValue(tftypes.String, "host-relay-1"),
					"description": tftypes.NewValue(tftypes.String, "initial relay"),
					attrWOVersion: tftypes.NewValue(tftypes.Number, 1),
					"status":      tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
				},
			),
			Config: cfgV1,
		},
	)
	if err != nil {
		t.Fatalf("plan create: %v", err)
	}

	assertNoProtoErrors(t, planCreate.Diagnostics)
	assertPasswordWONull(t, decodeUserValue(t, planCreate.PlannedState))

	// Step 2: Apply create.
	applyCreate, err := server.ApplyResourceChange(
		ctx,
		&tfprotov6.ApplyResourceChangeRequest{
			TypeName:       "smtp2go_user",
			PriorState:     nullUserValue(t),
			PlannedState:   planCreate.PlannedState,
			Config:         cfgV1,
			PlannedPrivate: planCreate.PlannedPrivate,
		},
	)
	if err != nil {
		t.Fatalf("apply create: %v", err)
	}

	assertNoProtoErrors(t, applyCreate.Diagnostics)

	stateV1 := decodeUserValue(t, applyCreate.NewState)
	assertStringAttr(t, stateV1, "id", "host-relay-1")
	assertStringAttr(t, stateV1, "username", "host-relay-1")
	assertStringAttr(t, stateV1, "description", "initial relay")
	assertStringAttr(t, stateV1, "status", "allowed")
	assertPasswordWONull(t, stateV1)

	if api.users["host-relay-1"] == nil || api.users["host-relay-1"].AuthValue != "first" {
		t.Fatalf("unexpected user on server after create: %+v", api.users["host-relay-1"])
	}

	// Step 3: Read and steady-state no-op plan.
	readSteady, err := server.ReadResource(
		ctx,
		&tfprotov6.ReadResourceRequest{
			TypeName:     "smtp2go_user",
			CurrentState: applyCreate.NewState,
			Private:      applyCreate.Private,
		},
	)
	if err != nil {
		t.Fatalf("read steady: %v", err)
	}

	assertNoProtoErrors(t, readSteady.Diagnostics)
	assertPasswordWONull(t, decodeUserValue(t, readSteady.NewState))

	planSteady, err := server.PlanResourceChange(
		ctx,
		&tfprotov6.PlanResourceChangeRequest{
			TypeName:         "smtp2go_user",
			PriorState:       readSteady.NewState,
			ProposedNewState: readSteady.NewState,
			Config:           cfgV1,
			PriorPrivate:     readSteady.Private,
		},
	)
	if err != nil {
		t.Fatalf("plan steady: %v", err)
	}

	assertNoProtoErrors(t, planSteady.Diagnostics)
	steadyAttrs := decodeUserValue(t, planSteady.PlannedState)
	assertStringAttr(t, steadyAttrs, "status", "allowed")
	assertPasswordWONull(t, steadyAttrs)

	// Step 4: Rotate password by incrementing password_wo_version to 2.
	cfgV2 := encodeUserValue(
		t,
		map[string]tftypes.Value{
			"username":    tftypes.NewValue(tftypes.String, "host-relay-1"),
			"description": tftypes.NewValue(tftypes.String, "initial relay"),
			attrWO:        tftypes.NewValue(tftypes.String, "second"),
			attrWOVersion: tftypes.NewValue(tftypes.Number, 2),
		},
	)

	proposedV2 := decodeUserValue(t, readSteady.NewState)
	proposedV2[attrWOVersion] = tftypes.NewValue(tftypes.Number, 2)

	planRotate, err := server.PlanResourceChange(
		ctx,
		&tfprotov6.PlanResourceChangeRequest{
			TypeName:         "smtp2go_user",
			PriorState:       readSteady.NewState,
			ProposedNewState: encodeUserValue(t, proposedV2),
			Config:           cfgV2,
			PriorPrivate:     readSteady.Private,
		},
	)
	if err != nil {
		t.Fatalf("plan rotate: %v", err)
	}

	assertNoProtoErrors(t, planRotate.Diagnostics)

	applyRotate, err := server.ApplyResourceChange(
		ctx,
		&tfprotov6.ApplyResourceChangeRequest{
			TypeName:       "smtp2go_user",
			PriorState:     readSteady.NewState,
			PlannedState:   planRotate.PlannedState,
			Config:         cfgV2,
			PlannedPrivate: planRotate.PlannedPrivate,
		},
	)
	if err != nil {
		t.Fatalf("apply rotate: %v", err)
	}

	assertNoProtoErrors(t, applyRotate.Diagnostics)
	assertPasswordWONull(t, decodeUserValue(t, applyRotate.NewState))

	if api.users["host-relay-1"].AuthValue != "second" {
		t.Fatalf("password after rotation = %q, want second", api.users["host-relay-1"].AuthValue)
	}

	// Step 5: Update description without rotating password.
	cfgDesc := encodeUserValue(
		t,
		map[string]tftypes.Value{
			"username":    tftypes.NewValue(tftypes.String, "host-relay-1"),
			"description": tftypes.NewValue(tftypes.String, "renamed relay"),
			attrWO:        tftypes.NewValue(tftypes.String, "second"),
			attrWOVersion: tftypes.NewValue(tftypes.Number, 2),
		},
	)

	proposedDesc := decodeUserValue(t, applyRotate.NewState)
	proposedDesc["description"] = tftypes.NewValue(tftypes.String, "renamed relay")

	planDesc, err := server.PlanResourceChange(
		ctx,
		&tfprotov6.PlanResourceChangeRequest{
			TypeName:         "smtp2go_user",
			PriorState:       applyRotate.NewState,
			ProposedNewState: encodeUserValue(t, proposedDesc),
			Config:           cfgDesc,
			PriorPrivate:     applyRotate.Private,
		},
	)
	if err != nil {
		t.Fatalf("plan description update: %v", err)
	}

	assertNoProtoErrors(t, planDesc.Diagnostics)

	applyDesc, err := server.ApplyResourceChange(
		ctx,
		&tfprotov6.ApplyResourceChangeRequest{
			TypeName:       "smtp2go_user",
			PriorState:     applyRotate.NewState,
			PlannedState:   planDesc.PlannedState,
			Config:         cfgDesc,
			PlannedPrivate: planDesc.PlannedPrivate,
		},
	)
	if err != nil {
		t.Fatalf("apply description update: %v", err)
	}

	assertNoProtoErrors(t, applyDesc.Diagnostics)
	assertPasswordWONull(t, decodeUserValue(t, applyDesc.NewState))

	if _, sentPassword := api.lastEditBody["email_password"]; sentPassword {
		t.Fatal("description-only update must not send email_password")
	}

	if api.users["host-relay-1"].Description != "renamed relay" {
		t.Fatalf("description = %q, want renamed relay", api.users["host-relay-1"].Description)
	}

	// Step 6: Delete removes user from server.
	applyDelete, err := server.ApplyResourceChange(
		ctx,
		&tfprotov6.ApplyResourceChangeRequest{
			TypeName:     "smtp2go_user",
			PriorState:   applyDesc.NewState,
			PlannedState: nullUserValue(t),
			Config:       nullUserValue(t),
		},
	)
	if err != nil {
		t.Fatalf("apply delete: %v", err)
	}

	assertNoProtoErrors(t, applyDelete.Diagnostics)
	if _, exists := api.users["host-relay-1"]; exists {
		t.Fatal("expected user to be deleted from fake server")
	}
}

func TestUserResourceImportWithoutPasswordReset(t *testing.T) {
	ctx := context.Background()
	const testKey = "bravo"

	api := newFakeSMTP2GOAPI(testKey)
	api.users["legacy-relay"] = &fakeSMTPUser{
		Username:    "legacy-relay",
		AuthValue:   "unchanged",
		Description: "pre-existing user",
		Status:      "allowed",
	}

	httpServer := httptest.NewServer(api.handler())
	defer httpServer.Close()

	server, diags := configureTestServer(t, httpServer.URL, testKey)
	assertNoProtoErrors(t, diags)

	importResp, err := server.ImportResourceState(
		ctx,
		&tfprotov6.ImportResourceStateRequest{
			TypeName: "smtp2go_user",
			ID:       "legacy-relay",
		},
	)
	if err != nil {
		t.Fatalf("import resource: %v", err)
	}

	assertNoProtoErrors(t, importResp.Diagnostics)
	if len(importResp.ImportedResources) != 1 {
		t.Fatalf("imported resources count = %d, want 1", len(importResp.ImportedResources))
	}

	readResp, err := server.ReadResource(
		ctx,
		&tfprotov6.ReadResourceRequest{
			TypeName:     "smtp2go_user",
			CurrentState: importResp.ImportedResources[0].State,
			Private:      importResp.ImportedResources[0].Private,
		},
	)
	if err != nil {
		t.Fatalf("read after import: %v", err)
	}

	assertNoProtoErrors(t, readResp.Diagnostics)
	attrs := decodeUserValue(t, readResp.NewState)
	assertStringAttr(t, attrs, "id", "legacy-relay")
	assertStringAttr(t, attrs, "username", "legacy-relay")
	assertStringAttr(t, attrs, "description", "pre-existing user")
	assertStringAttr(t, attrs, "status", "allowed")
	assertPasswordWONull(t, attrs)

	if !attrs[attrWOVersion].IsNull() {
		t.Fatalf(
			"password_wo_version must be null after import, got %s",
			attrs[attrWOVersion].String(),
		)
	}

	if api.addCalls != 0 || api.editCalls != 0 {
		t.Fatalf("import must not call add (%d) or edit (%d)", api.addCalls, api.editCalls)
	}

	if api.users["legacy-relay"].AuthValue != "unchanged" {
		t.Fatal("import modified the existing user's password")
	}
}

func TestUserResourceExternalDeletionDrift(t *testing.T) {
	ctx := context.Background()
	const testKey = "charlie"

	api := newFakeSMTP2GOAPI(testKey)
	httpServer := httptest.NewServer(api.handler())
	defer httpServer.Close()

	server, diags := configureTestServer(t, httpServer.URL, testKey)
	assertNoProtoErrors(t, diags)

	priorState := encodeUserValue(
		t,
		map[string]tftypes.Value{
			"id":          tftypes.NewValue(tftypes.String, "deleted-outside"),
			"username":    tftypes.NewValue(tftypes.String, "deleted-outside"),
			"description": tftypes.NewValue(tftypes.String, ""),
			attrWOVersion: tftypes.NewValue(tftypes.Number, 1),
			"status":      tftypes.NewValue(tftypes.String, "allowed"),
		},
	)

	readResp, err := server.ReadResource(
		ctx,
		&tfprotov6.ReadResourceRequest{
			TypeName:     "smtp2go_user",
			CurrentState: priorState,
		},
	)
	if err != nil {
		t.Fatalf("read missing user: %v", err)
	}

	assertNoProtoErrors(t, readResp.Diagnostics)
	val, err := readResp.NewState.Unmarshal(userObjectType())
	if err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}

	if !val.IsNull() {
		t.Fatalf("expected null state when user is absent externally, got %s", val.String())
	}
}

func TestUserResourceCreateRequiresPasswordAndRedactsErrors(t *testing.T) {
	ctx := context.Background()
	const testKey = "delta"
	const testPass = "echo"

	api := newFakeSMTP2GOAPI(testKey)
	httpServer := httptest.NewServer(api.handler())
	defer httpServer.Close()

	server, diags := configureTestServer(t, httpServer.URL, testKey)
	assertNoProtoErrors(t, diags)

	// Missing password_wo on Create fails.
	cfgNoPassword := encodeUserValue(
		t,
		map[string]tftypes.Value{
			"username":    tftypes.NewValue(tftypes.String, "no-pw-user"),
			"description": tftypes.NewValue(tftypes.String, ""),
		},
	)

	applyMissing, err := server.ApplyResourceChange(
		ctx,
		&tfprotov6.ApplyResourceChangeRequest{
			TypeName:   "smtp2go_user",
			PriorState: nullUserValue(t),
			PlannedState: encodeUserValue(
				t,
				map[string]tftypes.Value{
					"id":          tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
					"username":    tftypes.NewValue(tftypes.String, "no-pw-user"),
					"description": tftypes.NewValue(tftypes.String, ""),
					"status":      tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
				},
			),
			Config: cfgNoPassword,
		},
	)
	if err != nil {
		t.Fatalf("apply missing password: %v", err)
	}

	assertHasProtoError(t, applyMissing.Diagnostics)

	// Server error echoing secrets must be redacted in diagnostics.
	api.forceStatus = http.StatusBadRequest
	api.forceError = "failed with key=" + testKey + " password=" + testPass

	cfgWithPassword := encodeUserValue(
		t,
		map[string]tftypes.Value{
			"username":    tftypes.NewValue(tftypes.String, "redact-user"),
			"description": tftypes.NewValue(tftypes.String, ""),
			attrWO:        tftypes.NewValue(tftypes.String, testPass),
			attrWOVersion: tftypes.NewValue(tftypes.Number, 1),
		},
	)

	applyRedacted, err := server.ApplyResourceChange(
		ctx,
		&tfprotov6.ApplyResourceChangeRequest{
			TypeName:   "smtp2go_user",
			PriorState: nullUserValue(t),
			PlannedState: encodeUserValue(
				t,
				map[string]tftypes.Value{
					"id":          tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
					"username":    tftypes.NewValue(tftypes.String, "redact-user"),
					"description": tftypes.NewValue(tftypes.String, ""),
					attrWOVersion: tftypes.NewValue(tftypes.Number, 1),
					"status":      tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
				},
			),
			Config: cfgWithPassword,
		},
	)
	if err != nil {
		t.Fatalf("apply redacted error: %v", err)
	}

	errText := assertHasProtoError(t, applyRedacted.Diagnostics)
	if strings.Contains(errText, testKey) || strings.Contains(errText, testPass) {
		t.Fatalf("diagnostic leaked secret: %s", errText)
	}
}
