// Package gdrive is the part of the Google Drive v3 API the connector uses to share a file, over net/http alone.
package gdrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Herrscherd/herrscher-contracts/connector"

	"github.com/Herrscherd/herrscher-rclone-drive/driveapi"
)

const (
	// DefaultEndpoint is the only address a token is ever sent to.
	DefaultEndpoint = "https://www.googleapis.com"
	requestTimeout  = 30 * time.Second
	bodyBytes       = 1 << 20
	pageLimit       = 1000
	paramAllDrives  = "supportsAllDrives"
	userType        = "user"
	readerRole      = "reader"
	badRequest      = http.StatusBadRequest
	forbidden       = http.StatusForbidden
	notFound        = http.StatusNotFound
	serverFailure   = http.StatusInternalServerError
	fieldsLink      = "webViewLink"
	fieldsList      = "nextPageToken,permissions(id,type,role,emailAddress,permissionDetails(inherited))"
	queryNoNotify   = "false"
	queryAllDrives  = "true"
)

// ErrTooManyPages reports a permissions listing longer than the pages the client reads.
var ErrTooManyPages = errors.New("the drive lists more permissions pages than the connector reads")

// Client calls the Drive API with one access token. Endpoint is the address the calls go to; only the tests change it.
type Client struct {
	Endpoint string
	token    string
	http     *http.Client
}

// New is the client of the access token: no redirect is followed, and every request has a timeout.
func New(token string) *Client {
	return &Client{
		Endpoint: DefaultEndpoint,
		token:    token,
		http: &http.Client{
			Timeout: requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// StatusError reports a call the API answered with a status other than 2xx. It carries no part of the answer.
type StatusError struct {
	Op   string
	Code int
}

// Error names the call and its status.
func (e *StatusError) Error() string {
	return fmt.Sprintf("the drive refused %s with HTTP %d", e.Op, e.Code)
}

// NoAnswerError reports a call that got no answer from the API at all.
type NoAnswerError struct {
	Op    string
	Cause error
}

// Error names the call and what stopped it.
func (e *NoAnswerError) Error() string {
	return fmt.Sprintf("the drive did not answer %s: %v", e.Op, e.Cause)
}

// Unwrap returns what stopped the call.
func (e *NoAnswerError) Unwrap() error { return e.Cause }

// RemainingError names the addresses whose access could not be taken back, with the cause of each failure.
type RemainingError struct {
	Addresses []string
	Cause     error
}

// Error names the addresses left with access.
func (e *RemainingError) Error() string {
	return "could not take back the access of " + strings.Join(e.Addresses, ", ")
}

// Unwrap returns the causes of the failures.
func (e *RemainingError) Unwrap() error { return e.Cause }

// Link is the web link of the file, empty when the API gives none.
func (c *Client) Link(ctx context.Context, fileID string) (string, error) {
	var file struct {
		WebViewLink string `json:"webViewLink"`
	}
	err := c.do(ctx, "the link", http.MethodGet, filePath(fileID), url.Values{"fields": {fieldsLink}, paramAllDrives: {queryAllDrives}}, nil, &file)
	return file.WebViewLink, err
}

// Share gives read access to the file for each address the file does not already give access to, and returns the grants it added. A failure after the first add returns the grants added so far.
func (c *Client) Share(ctx context.Context, fileID string, addresses []string) ([]driveapi.Grant, error) {
	existing, err := c.permissions(ctx, fileID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", connector.ErrUnsent, err)
	}
	holders := holdersOf(existing)
	var grants []driveapi.Grant
	for _, address := range uniqueAddresses(addresses) {
		if holders[strings.ToLower(address)] {
			continue
		}
		cause := c.grant(ctx, fileID, address)
		if cause == nil {
			grants = append(grants, driveapi.Grant{Address: address})
			continue
		}
		added, failure := c.settleGrant(ctx, fileID, address, cause)
		if added {
			grants = append(grants, driveapi.Grant{Address: address})
		}
		if failure != nil {
			return grants, failure
		}
	}
	return grants, nil
}

// Unshare takes back the access of each address that holds direct read access, and leaves every other access as it is.
func (c *Client) Unshare(ctx context.Context, fileID string, addresses []string) error {
	targets := uniqueAddresses(addresses)
	if len(targets) == 0 {
		return nil
	}
	existing, err := c.permissions(ctx, fileID)
	if err != nil {
		return &RemainingError{Addresses: targets, Cause: err}
	}
	var remaining []string
	var causes []error
	for _, address := range targets {
		permission, ok := directReaderOf(existing, address)
		if !ok {
			continue
		}
		if err := c.revoke(ctx, fileID, permission.ID); err != nil && statusOf(err) != notFound {
			remaining = append(remaining, address)
			causes = append(causes, err)
		}
	}
	if len(remaining) == 0 {
		return nil
	}
	return &RemainingError{Addresses: remaining, Cause: errors.Join(causes...)}
}

type permission struct {
	ID           string   `json:"id"`
	Type         string   `json:"type"`
	Role         string   `json:"role"`
	EmailAddress string   `json:"emailAddress"`
	Details      []detail `json:"permissionDetails"`
}

type detail struct {
	Inherited bool `json:"inherited"`
}

func (p permission) inherited() bool {
	for _, detail := range p.Details {
		if detail.Inherited {
			return true
		}
	}
	return false
}

func (c *Client) permissions(ctx context.Context, fileID string) ([]permission, error) {
	var all []permission
	page := ""
	for range pageLimit {
		query := url.Values{"fields": {fieldsList}, paramAllDrives: {queryAllDrives}}
		if page != "" {
			query.Set("pageToken", page)
		}
		var listed struct {
			NextPageToken string       `json:"nextPageToken"`
			Permissions   []permission `json:"permissions"`
		}
		if err := c.do(ctx, "the permissions", http.MethodGet, filePath(fileID)+"/permissions", query, nil, &listed); err != nil {
			return nil, err
		}
		all = append(all, listed.Permissions...)
		if listed.NextPageToken == "" {
			return all, nil
		}
		page = listed.NextPageToken
	}
	return nil, ErrTooManyPages
}

func (c *Client) grant(ctx context.Context, fileID, address string) error {
	body := struct {
		Type         string `json:"type"`
		Role         string `json:"role"`
		EmailAddress string `json:"emailAddress"`
	}{Type: userType, Role: readerRole, EmailAddress: address}
	query := url.Values{"sendNotificationEmail": {queryNoNotify}, paramAllDrives: {queryAllDrives}}
	return c.do(ctx, "the share", http.MethodPost, filePath(fileID)+"/permissions", query, body, nil)
}

func (c *Client) revoke(ctx context.Context, fileID, permissionID string) error {
	return c.do(ctx, "the removal", http.MethodDelete, filePath(fileID)+"/permissions/"+url.PathEscape(permissionID), url.Values{paramAllDrives: {queryAllDrives}}, nil, nil)
}

func (c *Client) settleGrant(ctx context.Context, fileID, address string, cause error) (bool, error) {
	if code := statusOf(cause); code == badRequest || code == forbidden {
		return false, fmt.Errorf("%w: %w", &driveapi.AddressRefusedError{Address: address}, cause)
	}
	if !lostResponse(cause) {
		return false, cause
	}
	existing, err := c.permissions(ctx, fileID)
	if err != nil {
		return true, fmt.Errorf("%w: %w", driveapi.ErrOutcomeUnknown, err)
	}
	if holdersOf(existing)[strings.ToLower(address)] {
		return true, nil
	}
	return false, cause
}

func (c *Client) do(ctx context.Context, operation, method, path string, query url.Values, body, out any) error {
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.Endpoint+path+"?"+query.Encode(), payload)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(request)
	if err != nil {
		return &NoAnswerError{Op: operation, Cause: err}
	}
	return reply(response, operation, out)
}

func reply(response *http.Response, operation string, out any) error {
	return errors.Join(readReply(response, operation, out), response.Body.Close())
}

func readReply(response *http.Response, operation string, out any) error {
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return errors.Join(&StatusError{Op: operation, Code: response.StatusCode}, drain(response.Body))
	}
	if out == nil {
		return drain(response.Body)
	}
	return json.NewDecoder(io.LimitReader(response.Body, bodyBytes)).Decode(out)
}

func drain(body io.Reader) error {
	_, err := io.Copy(io.Discard, io.LimitReader(body, bodyBytes))
	return err
}

func statusOf(err error) int {
	status, ok := errors.AsType[*StatusError](err)
	if !ok {
		return 0
	}
	return status.Code
}

func lostResponse(err error) bool {
	status, ok := errors.AsType[*StatusError](err)
	return !ok || status.Code >= serverFailure
}

func filePath(fileID string) string {
	return "/drive/v3/files/" + url.PathEscape(fileID)
}

func holdersOf(permissions []permission) map[string]bool {
	holders := make(map[string]bool, len(permissions))
	for _, permission := range permissions {
		if permission.Type == userType && permission.EmailAddress != "" {
			holders[strings.ToLower(permission.EmailAddress)] = true
		}
	}
	return holders
}

func directReaderOf(permissions []permission, address string) (permission, bool) {
	for _, permission := range permissions {
		if permission.Type == userType && permission.Role == readerRole && !permission.inherited() && strings.EqualFold(permission.EmailAddress, address) {
			return permission, true
		}
	}
	return permission{}, false
}

func uniqueAddresses(addresses []string) []string {
	seen := make(map[string]bool, len(addresses))
	var unique []string
	for _, address := range addresses {
		key := strings.ToLower(address)
		if seen[key] {
			continue
		}
		seen[key] = true
		unique = append(unique, address)
	}
	return unique
}
