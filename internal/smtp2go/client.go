// Package smtp2go implements an HTTP client for managing SMTP users
// through the SMTP2GO REST API.
package smtp2go

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultAPIURL is the production SMTP2GO REST API base URL.
	DefaultAPIURL = "https://api.smtp2go.com/v3"

	// StatusAllowed is the SMTP2GO status for an active SMTP user.
	StatusAllowed = "allowed"

	keyHeader = "X-Smtp2go-Api-Key"

	addUserPath    = "/users/smtp/add"
	editUserPath   = "/users/smtp/edit"
	viewUserPath   = "/users/smtp/view"
	removeUserPath = "/users/smtp/remove"

	requestTimeout = 30 * time.Second
	responseLimit  = 1 << 20

	jsonMediaType  = "application/json"
	loopbackName   = "localhost"
	redactedSecret = "[redacted]"
)

var (
	errMissingAPIKey = errors.New("SMTP2GO API key is required")
	errInvalidAPIURL = errors.New(
		"api_url requires a host and HTTPS; HTTP is permitted only for localhost or a loopback IP address",
	)
	errDecodeResponse   = errors.New("cannot decode SMTP2GO response")
	errMissingResults   = errors.New("SMTP2GO response has no data.results")
	errUnmatchedUser    = errors.New("SMTP2GO response lists users without a matching username")
	errEncodeRequest    = errors.New("SMTP2GO request encoding failed")
	errRequestBuild     = errors.New("SMTP2GO request construction failed")
	errRequestSend      = errors.New("SMTP2GO HTTP request failed")
	errResponseRead     = errors.New("cannot read SMTP2GO response body")
	errUnexpectedStatus = errors.New("SMTP2GO API returned unexpected HTTP status")
)

// Client sends authenticated requests to the SMTP2GO REST API.
type Client struct {
	apiURL     string
	apiKey     string
	httpClient *http.Client
}

// User describes an SMTP user returned by SMTP2GO.
// It excludes email_password from decoded view responses.
type User struct {
	Username    string  `json:"username"`
	Description *string `json:"description,omitempty"`
	Status      string  `json:"status"`
}

type userRequestBody struct {
	Username       string
	AuthValue      string
	HasDescription bool
	Description    string
	Status         string
}

func (b userRequestBody) toPayload() map[string]string {
	payload := map[string]string{
		"username": b.Username,
	}
	if b.AuthValue != "" {
		payload["email_password"] = b.AuthValue
	}

	if b.HasDescription {
		payload["description"] = b.Description
	}

	if b.Status != "" {
		payload["status"] = b.Status
	}

	return payload
}

type errorData struct {
	Error string `json:"error"`
}

type errorEnvelope struct {
	Data errorData `json:"data"`
}

type viewData struct {
	Results *[]User `json:"results"`
}

type viewEnvelope struct {
	Data viewData `json:"data"`
}

// NewClient validates apiURL and constructs a Client using apiKey.
//
// Pass an empty apiURL to use DefaultAPIURL. HTTP is permitted only for
// localhost or a loopback IP address, and redirects are disabled.
//
// Example API URL:
//
//	"https://api.smtp2go.com/v3"
func NewClient(apiURL string, apiKey string) (*Client, error) {
	if apiURL == "" {
		apiURL = DefaultAPIURL
	}

	if apiKey == "" {
		return nil, errMissingAPIKey
	}

	parsed, err := url.Parse(apiURL)
	if err != nil {
		slog.Error("api_url parsing failed", "err", err)

		return nil, fmt.Errorf("api_url parsing failed: %w", err)
	}

	if !acceptsAPIURL(parsed) {
		return nil, errInvalidAPIURL
	}

	// Disable redirects to avoid sending the API key to another host.
	httpClient := &http.Client{
		Timeout: requestTimeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	return &Client{
		apiURL:     strings.TrimRight(apiURL, "/"),
		apiKey:     apiKey,
		httpClient: httpClient,
	}, nil
}

func acceptsAPIURL(parsed *url.URL) bool {
	if parsed.Host == "" {
		return false
	}

	if parsed.Scheme == "https" {
		return true
	}

	if parsed.Scheme != "http" {
		return false
	}

	hostname := parsed.Hostname()
	if hostname == loopbackName {
		return true
	}

	address := net.ParseIP(hostname)

	return address != nil && address.IsLoopback()
}

// AddUser creates a new SMTP user in SMTP2GO with status allowed.
//
// It sends a JSON POST request to /users/smtp/add and redacts both the API
// key and password from any returned error message.
//
// Example request body:
//
//	{"username":"relay-1","email_password":"[redacted]","description":"host","status":"allowed"}
func (c *Client) AddUser(
	ctx context.Context,
	username string,
	password string,
	description string,
) error {
	body := userRequestBody{
		Username:       username,
		AuthValue:      password,
		HasDescription: description != "",
		Description:    description,
		Status:         StatusAllowed,
	}

	status, response, err := c.post(ctx, addUserPath, body, password)
	if err != nil {
		return err
	}

	if status != http.StatusOK {
		return c.failure(ctx, addUserPath, status, parseErrorText(response), password)
	}

	return nil
}

// EditUser updates an existing SMTP user in SMTP2GO.
//
// It sends a JSON POST request to /users/smtp/edit with the updated
// description and optional password and status values.
//
// Example request body:
//
//	{"username":"relay-1","description":"updated relay","status":"allowed"}
func (c *Client) EditUser(
	ctx context.Context,
	username string,
	password string,
	description string,
	statusValue string,
) error {
	body := userRequestBody{
		Username:       username,
		AuthValue:      password,
		HasDescription: true,
		Description:    description,
		Status:         statusValue,
	}

	status, response, err := c.post(ctx, editUserPath, body, password)
	if err != nil {
		return err
	}

	if status != http.StatusOK {
		return c.failure(ctx, editUserPath, status, parseErrorText(response), password)
	}

	return nil
}

// ViewUser fetches an SMTP user by username.
//
// It reports a missing user only when SMTP2GO returns an empty data.results
// list, and omits email_password when decoding the response.
//
// Example response body:
//
//	{"data":{"results":[{"username":"relay-1","description":"host","status":"allowed"}]}}
func (c *Client) ViewUser(ctx context.Context, username string) (User, bool, error) {
	body := userRequestBody{Username: username}

	status, response, err := c.post(ctx, viewUserPath, body, "")
	if err != nil {
		return User{}, false, err
	}

	if status != http.StatusOK {
		return User{}, false, c.failure(ctx, viewUserPath, status, parseErrorText(response), "")
	}

	var envelope viewEnvelope
	if err := json.Unmarshal(response, &envelope); err != nil {
		// Omit the decoder error because the response body may contain email_password.
		slog.ErrorContext(
			ctx,
			"SMTP2GO response decode failed",
			"path",
			viewUserPath,
			"err",
			errDecodeResponse,
		)

		return User{}, false, fmt.Errorf("%w from %s", errDecodeResponse, viewUserPath)
	}

	if envelope.Data.Results == nil {
		slog.ErrorContext(
			ctx,
			"SMTP2GO response missing data.results",
			"path",
			viewUserPath,
			"err",
			errMissingResults,
		)

		return User{}, false, fmt.Errorf("%w from %s", errMissingResults, viewUserPath)
	}

	users := *envelope.Data.Results
	for _, user := range users {
		if user.Username == username {
			return user, true, nil
		}
	}

	if len(users) > 0 {
		slog.ErrorContext(
			ctx,
			"SMTP2GO response lists users without a matching username",
			"path",
			viewUserPath,
			"username",
			username,
			"err",
			errUnmatchedUser,
		)

		return User{}, false, fmt.Errorf(
			"%w from %s for username %s",
			errUnmatchedUser,
			viewUserPath,
			username,
		)
	}

	return User{}, false, nil
}

// RemoveUser deletes an SMTP user from SMTP2GO.
//
// It succeeds without error when SMTP2GO reports that the user is already
// absent.
//
// Example request body:
//
//	{"username":"relay-1"}
func (c *Client) RemoveUser(ctx context.Context, username string) error {
	body := userRequestBody{Username: username}

	status, response, err := c.post(ctx, removeUserPath, body, "")
	if err != nil {
		return err
	}

	if status == http.StatusOK {
		return nil
	}

	errorText := parseErrorText(response)
	if isAbsentUserError(status, errorText) {
		return nil
	}

	return c.failure(ctx, removeUserPath, status, errorText, "")
}

func isAbsentUserError(status int, errorText string) bool {
	if status == http.StatusNotFound {
		return true
	}

	if status != http.StatusBadRequest {
		return false
	}

	lower := strings.ToLower(errorText)

	return strings.Contains(lower, "not found") ||
		strings.Contains(lower, "does not exist") ||
		strings.Contains(lower, "no such") ||
		strings.Contains(lower, "unable to find") ||
		strings.Contains(lower, "unknown user")
}

func (c *Client) post(
	ctx context.Context,
	apiPath string,
	body userRequestBody,
	password string,
) (int, []byte, error) {
	document, err := json.Marshal(body.toPayload())
	if err != nil {
		// Omit the encoding error because the request body may contain the password.
		slog.ErrorContext(
			ctx,
			"SMTP2GO request encoding failed",
			"path",
			apiPath,
			"err",
			errEncodeRequest,
		)

		return 0, nil, fmt.Errorf("%w for %s", errEncodeRequest, apiPath)
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		c.apiURL+apiPath,
		bytes.NewReader(document),
	)
	if err != nil {
		redacted := c.redact(err.Error(), password)
		slog.ErrorContext(
			ctx,
			"SMTP2GO request construction failed",
			"path",
			apiPath,
			"err",
			redacted,
		)

		return 0, nil, fmt.Errorf("%w for %s: %s", errRequestBuild, apiPath, redacted)
	}

	request.Header.Set("Content-Type", jsonMediaType)
	request.Header.Set("Accept", jsonMediaType)
	request.Header.Set(keyHeader, c.apiKey)

	response, err := c.httpClient.Do(request)
	if err != nil {
		redacted := c.redact(err.Error(), password)
		slog.ErrorContext(ctx, "SMTP2GO HTTP request failed", "path", apiPath, "err", redacted)

		return 0, nil, fmt.Errorf("%w to %s: %s", errRequestSend, apiPath, redacted)
	}

	defer func() { _ = response.Body.Close() }()

	content, err := io.ReadAll(io.LimitReader(response.Body, responseLimit))
	if err != nil {
		redacted := c.redact(err.Error(), password)
		slog.ErrorContext(
			ctx,
			"SMTP2GO response body read failed",
			"path",
			apiPath,
			"err",
			redacted,
		)

		return 0, nil, fmt.Errorf("%w for %s: %s", errResponseRead, apiPath, redacted)
	}

	return response.StatusCode, content, nil
}

func (c *Client) failure(
	ctx context.Context,
	apiPath string,
	status int,
	errorText string,
	password string,
) error {
	visibleText := c.redact(errorText, password)
	slog.ErrorContext(
		ctx,
		"SMTP2GO API returned unexpected HTTP status",
		"path",
		apiPath,
		"status",
		status,
		"err",
		visibleText,
	)

	return fmt.Errorf("%w %d for %s: %s", errUnexpectedStatus, status, apiPath, visibleText)
}

func (c *Client) redact(text string, password string) string {
	return redactSecret(redactSecret(text, c.apiKey), password)
}

func parseErrorText(response []byte) string {
	var envelope errorEnvelope
	if err := json.Unmarshal(response, &envelope); err != nil {
		return ""
	}

	return envelope.Data.Error
}

func redactSecret(text string, secret string) string {
	if secret == "" {
		return text
	}

	return strings.ReplaceAll(text, secret, redactedSecret)
}
