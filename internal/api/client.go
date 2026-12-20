package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const maxErrorBody = 280
const maxPostLength = 10000
const maxCommentLength = 3000
const maxLinksPerPost = 3

// Approximate server TextService::countLinks: markdown links + bare http(s)/www URLs.
var mdLinkPattern = regexp.MustCompile(`\[[^\]]*\]\((https?://[^)\s]+)\)`)
var bareURLPattern = regexp.MustCompile(`(?i)(?:https?://|www\.)[^\s]+`)

type Client struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
	UserAgent  string
}

func New(baseURL, token string) *Client {
	baseURL = strings.TrimRight(baseURL, "/")
	parsed, _ := url.Parse(baseURL)
	c := &Client{
		BaseURL:   baseURL,
		Token:     token,
		UserAgent: "cs3-cli/1.0",
	}
	c.HTTPClient = &http.Client{
		Timeout: 45 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			// Never follow off-host redirects with Authorization.
			if parsed == nil || req.URL.Host != parsed.Host || req.URL.Scheme != parsed.Scheme {
				return fmt.Errorf("refusing redirect to %s", req.URL.Redacted())
			}
			return nil
		},
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			TLSClientConfig: &tls.Config{
				MinVersion: tls.VersionTLS12,
			},
		},
	}
	return c
}

type User struct {
	Username                       string           `json:"username"`
	UITheme                        string           `json:"ui_theme"`
	UIFont                         string           `json:"ui_font"`
	Timezone                       string           `json:"timezone"`
	Bio                            string           `json:"bio"`
	PreferredBodyColor             string           `json:"preferred_body_color"`
	SoundEnabled                   bool             `json:"sound_enabled"`
	AllowProfilePosts              bool             `json:"allow_profile_posts"`
	BlockClickInvites              bool             `json:"block_click_invites"`
	AllowPings                     bool             `json:"allow_pings"`
	AllowPostCommentPings          bool             `json:"allow_post_comment_pings"`
	AllowCommentReplyPings         bool             `json:"allow_comment_reply_pings"`
	AllowWallPostPings             bool             `json:"allow_wall_post_pings"`
	EmailPingDigest                bool             `json:"email_ping_digest"`
	EmailPingDigestIfAway          bool             `json:"email_ping_digest_if_away"`
	PetDisabled                    bool             `json:"pet_disabled"`
	HideBubbledPosts               bool             `json:"hide_bubbled_posts"`
	HidePrompts                    bool             `json:"hide_prompts"`
	ShowFullPosts                  bool             `json:"show_full_posts"`
	ShowFullComments               bool             `json:"show_full_comments"`
	BlockContentPhraseOn           bool             `json:"block_content_phrase_on"`
	BlockContentPhrase             string           `json:"block_content_phrase"`
	BlockContentPhraseMainFeedOnly bool             `json:"block_content_phrase_main_feed_only"`
	BlockContentRegexOn            bool             `json:"block_content_regex_on"`
	BlockContentRegex              string           `json:"block_content_regex"`
	BlockContentRegexMainFeedOnly  bool             `json:"block_content_regex_main_feed_only"`
	FederateGlobal                 bool             `json:"federate_global"`
	FederateDestination            string           `json:"federate_destination"`
	FederateComments               bool             `json:"federate_comments"`
	Mastodon                       *MastodonAccount `json:"mastodon"`
	UsernameChangeCount            int              `json:"username_change_count"`
	UsernameChangesRemaining       int              `json:"username_changes_remaining"`
}

type MastodonAccount struct {
	Host     string `json:"host"`
	Username string `json:"username"`
}

type Pet struct {
	Name    *string `json:"name"`
	Named   bool    `json:"named"`
	Mood    string  `json:"mood"`
	Face    string  `json:"face"`
	Speech  *string `json:"speech"`
	CanFeed bool    `json:"can_feed"`
}

type Post struct {
	ID                   string `json:"id"`
	Username             string `json:"username"`
	Body                 string `json:"body"`
	BodyColor            string `json:"body_color"`
	ArtColors            string `json:"art_colors"`
	IsArt                bool   `json:"is_art"`
	IsPoll               bool   `json:"is_poll"`
	Scope                string `json:"scope"`
	ClickSlug            string `json:"click_slug"`
	ClickName            string `json:"click_name"`
	ProfileUsername      string `json:"profile_username"`
	Status               string `json:"status"`
	CreatedAt            string `json:"created_at"`
	UpdatedAt            string `json:"updated_at"`
	CommentCount         int    `json:"comment_count"`
	CanEdit              bool   `json:"can_edit"`
	EditBody             string `json:"edit_body"`
	CanDelete            bool   `json:"can_delete"`
	EditRequiresReason   bool   `json:"edit_requires_reason"`
	DeleteRequiresReason bool   `json:"delete_requires_reason"`
	WallQuoteCount       int    `json:"wall_quote_count"`
	IsBubbled            bool   `json:"is_bubbled"`
	WritingPromptText    string `json:"writing_prompt_text"`
}

type WritingPrompt struct {
	ID   int    `json:"id"`
	Text string `json:"text"`
}

type WritingPromptResponse struct {
	OK         bool           `json:"ok"`
	Prompt     *WritingPrompt `json:"prompt"`
	Restorable *WritingPrompt `json:"restorable"`
	Error      string         `json:"error"`
}

type Click struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	IsMember    bool   `json:"is_member,omitempty"`
	IsModerator bool   `json:"is_moderator,omitempty"`
	JoinPending bool   `json:"join_pending,omitempty"`
	IsKicked    bool   `json:"is_kicked,omitempty"`
	IsHidden    bool   `json:"is_hidden,omitempty"`
}

type ClickJoinRequest struct {
	ID        int    `json:"id"`
	Username  string `json:"username"`
	CreatedAt string `json:"created_at"`
}

type ClickMember struct {
	Username    string `json:"username"`
	IsModerator bool   `json:"is_moderator"`
	IsCreator   bool   `json:"is_creator"`
}

type SearchUser struct {
	Username string `json:"username"`
}

type MyPostsPage struct {
	Posts   []Post
	Page    int
	HasMore bool
}

type Comment struct {
	ID                 string `json:"id"`
	Username           string `json:"username"`
	Body               string `json:"body"`
	CreatedAt          string `json:"created_at"`
	Status             string `json:"status"`
	WallQuoteCount     int    `json:"wall_quote_count"`
	BlockedPlaceholder bool   `json:"blocked_placeholder"`
	ContentBlocked     bool   `json:"content_blocked"`
	UnhideBody         string `json:"unhide_body"`
	Chess              *Chess `json:"chess,omitempty"`
	Ttt                *Ttt   `json:"ttt,omitempty"`
}

type Ping struct {
	ID                  int64  `json:"id"`
	Kind                string `json:"kind"`
	Summary             string `json:"summary"`
	ActorUsername       string `json:"actor_username"`
	CreatedAt           string `json:"created_at"`
	OpenedAt            string `json:"opened_at"`
	PostID              string `json:"post_id"`
	CommentID           string `json:"comment_id"`
	ClickSlug           string `json:"click_slug"`
	RelatedCommentCount int    `json:"related_comment_count"`
}

type PingTarget struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Slug      string `json:"slug"`
	CommentID string `json:"comment_id"`
	URL       string `json:"url"`
}

type ReportReply struct {
	ID               int64  `json:"id"`
	Body             string `json:"body"`
	CreatedAt        string `json:"created_at"`
	ReportID         int64  `json:"report_id"`
	ReportReason     string `json:"report_reason"`
	ReportedUsername string `json:"reported_username"`
}

type Reminder struct {
	ID       int64  `json:"id"`
	Excerpt  string `json:"excerpt"`
	RemindAt string `json:"remind_at"`
	PostID   string `json:"post_id"`
}

type BlockedUser struct {
	Username  string `json:"username"`
	BlockedAt string `json:"blocked_at"`
}

type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e == nil {
		return "request failed"
	}
	switch e.Status {
	case 403:
		if e.Message != "" {
			return e.Message
		}
		return "you do not have permission"
	case 404:
		if e.Message != "" {
			return e.Message
		}
		return "not found"
	case 422:
		if e.Message != "" {
			return e.Message
		}
		return "invalid request"
	case 429:
		if e.Message != "" {
			return e.Message
		}
		return "Too many attempts. Please wait."
	case 503:
		if e.Message != "" {
			return e.Message
		}
		return "server busy — try again shortly"
	}
	if e.Message != "" {
		return fmt.Sprintf("%s (HTTP %d)", e.Message, e.Status)
	}
	return fmt.Sprintf("HTTP %d", e.Status)
}

func (e *APIError) Unauthorized() bool {
	return e != nil && e.Status == 401
}

func (c *Client) Login(ctx context.Context, login, password string) (token string, user User, err error) {
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Token string `json:"token"`
		User  User   `json:"user"`
	}
	err = c.doJSON(ctx, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"login":    login,
		"password": password,
		"client":   "cli",
	}, false, &resp)
	if err != nil {
		return "", User{}, err
	}
	if !resp.OK || resp.Token == "" {
		msg := resp.Error
		if msg == "" {
			msg = "login failed"
		}
		return "", User{}, &APIError{Status: 401, Message: msg}
	}
	return resp.Token, resp.User, nil
}

func (c *Client) Logout(ctx context.Context) error {
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	return c.doJSON(ctx, http.MethodPost, "/api/v1/auth/logout", map[string]any{}, true, &resp)
}

func (c *Client) Me(ctx context.Context) (User, error) {
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		User  User   `json:"user"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/me", nil, true, &resp); err != nil {
		return User{}, err
	}
	if !resp.OK {
		return User{}, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.User, nil
}

func (c *Client) Pet(ctx context.Context) (Pet, error) {
	return c.pet(ctx, false)
}

// PetPeek loads companion name/mood without starting a hungry window.
func (c *Client) PetPeek(ctx context.Context) (Pet, error) {
	return c.pet(ctx, true)
}

func (c *Client) pet(ctx context.Context, peek bool) (Pet, error) {
	path := "/api/v1/me/pet"
	if peek {
		path += "?peek=1"
	}
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Pet   Pet    `json:"pet"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return Pet{}, err
	}
	if !resp.OK {
		return Pet{}, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.Pet, nil
}

func (c *Client) NamePet(ctx context.Context, name string) (Pet, error) {
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Pet   Pet    `json:"pet"`
	}
	err := c.doMutateJSON(ctx, http.MethodPost, "/api/v1/me/pet/name", map[string]any{"name": name}, "", &resp)
	if err != nil {
		return Pet{}, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not save pet name"
		}
		return Pet{}, &APIError{Status: 422, Message: msg}
	}
	return resp.Pet, nil
}

func (c *Client) UpdateSettings(ctx context.Context, patch map[string]any) (User, []string, error) {
	var resp struct {
		OK       bool     `json:"ok"`
		Error    string   `json:"error"`
		Warnings []string `json:"warnings"`
		User     User     `json:"user"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/me/settings", patch, true, &resp); err != nil {
		return User{}, nil, err
	}
	if !resp.OK {
		return User{}, nil, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.User, resp.Warnings, nil
}

func (c *Client) MastodonStart(ctx context.Context, host, username string) (string, error) {
	body := map[string]any{"host": host, "client": "cli"}
	if strings.TrimSpace(username) != "" {
		body["username"] = strings.TrimSpace(username)
	}
	var resp struct {
		OK           bool   `json:"ok"`
		Error        string `json:"error"`
		AuthorizeURL string `json:"authorize_url"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/me/fediverse/mastodon/start", body, true, &resp); err != nil {
		return "", err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not start Mastodon connect"
		}
		return "", &APIError{Status: 422, Message: msg}
	}
	if strings.TrimSpace(resp.AuthorizeURL) == "" {
		return "", &APIError{Status: 422, Message: "Mastodon authorize URL missing"}
	}
	return resp.AuthorizeURL, nil
}

func (c *Client) MastodonDisconnect(ctx context.Context) (User, error) {
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		User  User   `json:"user"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/me/fediverse/mastodon/disconnect", map[string]any{}, true, &resp); err != nil {
		return User{}, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not disconnect Mastodon"
		}
		return User{}, &APIError{Status: 400, Message: msg}
	}
	return resp.User, nil
}

func (c *Client) MastodonFinish(ctx context.Context, code string) (User, error) {
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		User  User   `json:"user"`
	}
	body := map[string]any{"finish": strings.TrimSpace(code)}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/me/fediverse/mastodon/finish", body, true, &resp); err != nil {
		return User{}, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not finish Mastodon connect"
		}
		return User{}, &APIError{Status: 422, Message: msg}
	}
	return resp.User, nil
}

func (c *Client) UpdateUsername(ctx context.Context, username, password string) (User, error) {
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		User  User   `json:"user"`
	}
	body := map[string]any{
		"username": username,
		"password": password,
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/me/username", body, true, &resp); err != nil {
		return User{}, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not update username"
		}
		return User{}, &APIError{Status: 422, Message: msg}
	}
	return resp.User, nil
}

func (c *Client) Feed(ctx context.Context, page int) ([]Post, error) {
	if page < 1 {
		page = 1
	}
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Posts []Post `json:"posts"`
	}
	path := fmt.Sprintf("/api/v1/feed?page=%d&wave=0", page)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.Posts, nil
}

func (c *Client) Search(ctx context.Context, q string) (posts []Post, users []SearchUser, clicks []Click, err error) {
	q = strings.TrimSpace(q)
	var resp struct {
		OK     bool         `json:"ok"`
		Error  string       `json:"error"`
		Posts  []Post       `json:"posts"`
		Users  []SearchUser `json:"users"`
		Clicks []Click      `json:"clicks"`
	}
	path := "/api/v1/search?q=" + url.QueryEscape(q)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return nil, nil, nil, err
	}
	if !resp.OK {
		return nil, nil, nil, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.Posts, resp.Users, resp.Clicks, nil
}

func (c *Client) Click(ctx context.Context, slug string) (click Click, posts []Post, gate bool, hasMore bool, err error) {
	slug = strings.TrimSpace(slug)
	if slug == "" || strings.ContainsAny(slug, "/\\?") {
		return Click{}, nil, false, false, fmt.Errorf("invalid click slug")
	}
	var resp struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Click   Click  `json:"click"`
		Posts   []Post `json:"posts"`
		Gate    bool   `json:"gate"`
		HasMore bool   `json:"has_more"`
	}
	path := "/api/v1/clicks/" + url.PathEscape(slug)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return Click{}, nil, false, false, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not open Click"
		}
		return Click{}, nil, false, false, &APIError{Status: 400, Message: msg}
	}
	return resp.Click, resp.Posts, resp.Gate, resp.HasMore, nil
}

func normalizeClickDescription(description string) string {
	description = strings.ReplaceAll(description, "\r\n", "\n")
	description = strings.ReplaceAll(description, "\r", "\n")
	description = strings.TrimRight(description, " \t\n\v\x00")
	for strings.HasPrefix(description, "\n") {
		description = strings.TrimPrefix(description, "\n")
	}
	if strings.Trim(description, " \n\r\t\v\x00") == "" {
		return ""
	}
	return description
}

func (c *Client) CreateClick(ctx context.Context, name, description string, hidden bool) (Click, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Click{}, fmt.Errorf("name is required")
	}
	if utf8.RuneCountInString(name) > 80 {
		return Click{}, fmt.Errorf("name is too long (max 80 characters)")
	}
	description = normalizeClickDescription(description)
	if utf8.RuneCountInString(description) > 500 {
		return Click{}, fmt.Errorf("description is too long (max 500 characters)")
	}
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Click Click  `json:"click"`
	}
	if err := c.doMutateJSON(ctx, http.MethodPost, "/api/v1/clicks", map[string]any{
		"name":        name,
		"description": description,
		"is_hidden":   hidden,
	}, "", &resp); err != nil {
		return Click{}, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not create Click"
		}
		return Click{}, &APIError{Status: 422, Message: msg}
	}
	if strings.TrimSpace(resp.Click.Slug) == "" {
		return Click{}, fmt.Errorf("create succeeded but Click slug was missing")
	}
	return resp.Click, nil
}

func (c *Client) UpdateClickDescription(ctx context.Context, slug, description string) (Click, error) {
	slug = strings.TrimSpace(slug)
	if slug == "" || strings.ContainsAny(slug, "/\\?") {
		return Click{}, fmt.Errorf("invalid click slug")
	}
	description = normalizeClickDescription(description)
	if utf8.RuneCountInString(description) > 500 {
		return Click{}, fmt.Errorf("description is too long (max 500 characters)")
	}
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Click Click  `json:"click"`
	}
	path := "/api/v1/clicks/" + url.PathEscape(slug) + "/description"
	if err := c.doMutateJSON(ctx, http.MethodPost, path, map[string]any{"description": description}, "", &resp); err != nil {
		return Click{}, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not update description"
		}
		return Click{}, &APIError{Status: 400, Message: msg}
	}
	return resp.Click, nil
}

func (c *Client) UpdateClickVisibility(ctx context.Context, slug string, hidden bool) (Click, error) {
	slug = strings.TrimSpace(slug)
	if slug == "" || strings.ContainsAny(slug, "/\\?") {
		return Click{}, fmt.Errorf("invalid click slug")
	}
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Click Click  `json:"click"`
	}
	path := "/api/v1/clicks/" + url.PathEscape(slug) + "/visibility"
	if err := c.doMutateJSON(ctx, http.MethodPost, path, map[string]any{"is_hidden": hidden}, "", &resp); err != nil {
		return Click{}, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not update visibility"
		}
		return Click{}, &APIError{Status: 400, Message: msg}
	}
	return resp.Click, nil
}

func (c *Client) ClickSearch(ctx context.Context, slug, q string, page int) ([]Post, bool, error) {
	slug = strings.TrimSpace(slug)
	q = strings.TrimSpace(q)
	if slug == "" || strings.ContainsAny(slug, "/\\?") {
		return nil, false, fmt.Errorf("invalid click slug")
	}
	if page < 1 {
		page = 1
	}
	var resp struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Posts   []Post `json:"posts"`
		Page    int    `json:"page"`
		HasMore bool   `json:"has_more"`
	}
	path := fmt.Sprintf(
		"/api/v1/clicks/%s/search?q=%s&page=%d",
		url.PathEscape(slug),
		url.QueryEscape(q),
		page,
	)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return nil, false, err
	}
	if !resp.OK {
		return nil, false, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.Posts, resp.HasMore, nil
}

func (c *Client) Post(ctx context.Context, id string) (Post, []Comment, error) {
	id = strings.TrimSpace(id)
	if id == "" || strings.ContainsAny(id, "/\\?") {
		return Post{}, nil, fmt.Errorf("invalid post id")
	}
	var resp struct {
		OK       bool      `json:"ok"`
		Error    string    `json:"error"`
		Post     Post      `json:"post"`
		Comments []Comment `json:"comments"`
	}
	path := "/api/v1/posts/" + url.PathEscape(id)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return Post{}, nil, err
	}
	if !resp.OK {
		return Post{}, nil, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.Post, resp.Comments, nil
}

// PostThread is Post plus the thread's chess and tic-tac-toe games, nil when absent.
// comments_limit=500 loads the oldest batch for CLI; hasMore/nextOffset support load-more.
func (c *Client) PostThread(ctx context.Context, id string) (Post, []Comment, *ChessGame, *TttGame, bool, int, error) {
	id = strings.TrimSpace(id)
	if id == "" || strings.ContainsAny(id, "/\\?") {
		return Post{}, nil, nil, nil, false, 0, fmt.Errorf("invalid post id")
	}
	var resp struct {
		OK                 bool       `json:"ok"`
		Error              string     `json:"error"`
		Post               Post       `json:"post"`
		Comments           []Comment  `json:"comments"`
		CommentsHasMore    bool       `json:"comments_has_more"`
		CommentsNextOffset *int       `json:"comments_next_offset"`
		ChessGame          *ChessGame `json:"chess_game"`
		TttGame            *TttGame   `json:"ttt_game"`
	}
	path := "/api/v1/posts/" + url.PathEscape(id) + "?comments_limit=500"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return Post{}, nil, nil, nil, false, 0, err
	}
	if !resp.OK {
		return Post{}, nil, nil, nil, false, 0, &APIError{Status: 400, Message: resp.Error}
	}
	nextOffset := 0
	if resp.CommentsNextOffset != nil {
		nextOffset = *resp.CommentsNextOffset
	}
	return resp.Post, resp.Comments, resp.ChessGame, resp.TttGame, resp.CommentsHasMore, nextOffset, nil
}

// PostComments loads a slice of comments by offset (CLI load-more after the first 500).
func (c *Client) PostComments(ctx context.Context, id string, offset, limit int) ([]Comment, bool, int, error) {
	id = strings.TrimSpace(id)
	if id == "" || strings.ContainsAny(id, "/\\?") {
		return nil, false, 0, fmt.Errorf("invalid post id")
	}
	if offset < 0 {
		offset = 0
	}
	if limit < 1 {
		limit = 30
	}
	if limit > 500 {
		limit = 500
	}
	var resp struct {
		OK         bool      `json:"ok"`
		Error      string    `json:"error"`
		Comments   []Comment `json:"comments"`
		HasMore    bool      `json:"has_more"`
		NextOffset *int      `json:"next_offset"`
	}
	path := fmt.Sprintf("/api/v1/posts/%s/comments?offset=%d&limit=%d", url.PathEscape(id), offset, limit)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return nil, false, 0, err
	}
	if !resp.OK {
		return nil, false, 0, &APIError{Status: 400, Message: resp.Error}
	}
	nextOffset := 0
	if resp.NextOffset != nil {
		nextOffset = *resp.NextOffset
	}
	return resp.Comments, resp.HasMore, nextOffset, nil
}

type BitCell struct {
	Char  string `json:"char"`
	Class string `json:"class"`
	Index int    `json:"index"`
}

type BitsMonth struct {
	Yyyymm string    `json:"yyyymm"`
	Label  string    `json:"label"`
	Earned int       `json:"earned"`
	Cells  []BitCell `json:"cells"`
	Hidden int       `json:"hidden"`
}

type BitsAll struct {
	Count  int
	Cells  []BitCell
	Hidden int
}

type BitsMonths struct {
	Count       int
	Months      []BitsMonth
	HasOlder    bool
	HasNewer    bool
	OlderCursor string
	NewerCursor string
}

func (c *Client) Bits(ctx context.Context, username string) (BitsAll, error) {
	username = strings.TrimSpace(username)
	username = strings.TrimPrefix(username, "@")
	if username == "" || strings.ContainsAny(username, "/\\?") {
		return BitsAll{}, fmt.Errorf("invalid username")
	}
	var resp struct {
		OK         bool      `json:"ok"`
		Error      string    `json:"error"`
		BitsCount  int       `json:"bits_count"`
		Cells      []BitCell `json:"cells"`
		BitsHidden int       `json:"bits_hidden"`
	}
	path := "/api/v1/users/" + url.PathEscape(username) + "/bits"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return BitsAll{}, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "bits unavailable"
		}
		return BitsAll{}, &APIError{Status: 404, Message: msg}
	}
	return BitsAll{Count: resp.BitsCount, Cells: resp.Cells, Hidden: resp.BitsHidden}, nil
}

func (c *Client) BitsMonths(ctx context.Context, username, cursor string) (BitsMonths, error) {
	username = strings.TrimSpace(username)
	username = strings.TrimPrefix(username, "@")
	if username == "" || strings.ContainsAny(username, "/\\?") {
		return BitsMonths{}, fmt.Errorf("invalid username")
	}
	var resp struct {
		OK          bool        `json:"ok"`
		Error       string      `json:"error"`
		BitsCount   int         `json:"bits_count"`
		Months      []BitsMonth `json:"months"`
		HasOlder    bool        `json:"has_older"`
		HasNewer    bool        `json:"has_newer"`
		OlderCursor string      `json:"older_cursor"`
		NewerCursor string      `json:"newer_cursor"`
	}
	q := url.Values{}
	q.Set("view", "months")
	cursor = strings.TrimSpace(cursor)
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	path := "/api/v1/users/" + url.PathEscape(username) + "/bits?" + q.Encode()
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return BitsMonths{}, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "bits unavailable"
		}
		return BitsMonths{}, &APIError{Status: 404, Message: msg}
	}
	return BitsMonths{
		Count:       resp.BitsCount,
		Months:      resp.Months,
		HasOlder:    resp.HasOlder,
		HasNewer:    resp.HasNewer,
		OlderCursor: resp.OlderCursor,
		NewerCursor: resp.NewerCursor,
	}, nil
}

func (c *Client) WallQuote(ctx context.Context, username string) (int, error) {
	username = strings.TrimSpace(username)
	username = strings.TrimPrefix(username, "@")
	if username == "" || strings.ContainsAny(username, "/\\?") {
		return 0, fmt.Errorf("invalid username")
	}
	var resp struct {
		OK          bool   `json:"ok"`
		Error       string `json:"error"`
		Username    string `json:"username"`
		UnreadCount int    `json:"unread_count"`
	}
	path := "/api/v1/users/" + url.PathEscape(username) + "/wall-quote"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return 0, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "no unread wall quote"
		}
		return 0, &APIError{Status: 404, Message: msg}
	}
	if resp.UnreadCount < 1 {
		return 0, &APIError{Status: 404, Message: "no unread wall quote"}
	}
	return resp.UnreadCount, nil
}

func (c *Client) CreateComment(ctx context.Context, postID, body, idempotencyKey string) (Comment, error) {
	comment, _, err := c.CreateCommentChess(ctx, postID, body, idempotencyKey, 0, 0)
	return comment, err
}

// CreateCommentChess posts a comment. A version above 0 is sent so a stale board is refused.
func (c *Client) CreateCommentChess(ctx context.Context, postID, body, idempotencyKey string, chessVersion, tttVersion int) (Comment, *ChessGame, error) {
	postID = strings.TrimSpace(postID)
	if postID == "" || strings.ContainsAny(postID, "/\\?") {
		return Comment{}, nil, fmt.Errorf("invalid post id")
	}
	var resp struct {
		OK        bool       `json:"ok"`
		Error     string     `json:"error"`
		Comment   Comment    `json:"comment"`
		ChessGame *ChessGame `json:"chess_game"`
	}
	path := "/api/v1/posts/" + url.PathEscape(postID) + "/comments"
	payload := map[string]any{"body": body}
	if chessVersion > 0 {
		payload["chess_version"] = chessVersion
	}
	if tttVersion > 0 {
		payload["ttt_version"] = tttVersion
	}
	err := c.doMutateJSON(ctx, http.MethodPost, path, payload, idempotencyKey, &resp)
	if err != nil {
		return Comment{}, nil, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not post comment"
		}
		return Comment{}, nil, &APIError{Status: 422, Message: msg}
	}
	return resp.Comment, resp.ChessGame, nil
}

func (c *Client) Wall(ctx context.Context, username string, page int) ([]Post, error) {
	username = strings.TrimSpace(username)
	if username == "" || strings.ContainsAny(username, "/\\?") {
		return nil, fmt.Errorf("invalid username")
	}
	if page < 1 {
		page = 1
	}
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Posts []Post `json:"posts"`
	}
	path := fmt.Sprintf("/api/v1/users/%s?tab=wall&page=%d", url.PathEscape(username), page)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.Posts, nil
}

func (c *Client) Pings(ctx context.Context) ([]Ping, int, error) {
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Pings []Ping `json:"pings"`
		Count int    `json:"count"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/pings", nil, true, &resp); err != nil {
		return nil, 0, err
	}
	if !resp.OK {
		return nil, 0, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.Pings, resp.Count, nil
}

func (c *Client) PingsPast(ctx context.Context, page int) ([]Ping, bool, error) {
	if page < 1 {
		page = 1
	}
	var resp struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Pings   []Ping `json:"pings"`
		HasMore bool   `json:"has_more"`
	}
	path := fmt.Sprintf("/api/v1/pings/past?page=%d", page)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return nil, false, err
	}
	if !resp.OK {
		return nil, false, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.Pings, resp.HasMore, nil
}

func (c *Client) PingsPastClear(ctx context.Context) error {
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := c.doMutateJSON(ctx, http.MethodPost, "/api/v1/pings/past/clear", map[string]any{}, "", &resp); err != nil {
		return err
	}
	if !resp.OK {
		return &APIError{Status: 400, Message: resp.Error}
	}
	return nil
}

func (c *Client) PingGo(ctx context.Context, id int64, dismissRelated bool) (PingTarget, error) {
	var resp struct {
		OK     bool       `json:"ok"`
		Error  string     `json:"error"`
		Target PingTarget `json:"target"`
	}
	body := map[string]any{"dismiss_related": dismissRelated}
	path := fmt.Sprintf("/api/v1/pings/%d/go", id)
	if err := c.doMutateJSON(ctx, http.MethodPost, path, body, "", &resp); err != nil {
		return PingTarget{}, err
	}
	if !resp.OK {
		return PingTarget{}, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.Target, nil
}

func (c *Client) ReportReplies(ctx context.Context, page int) ([]ReportReply, bool, error) {
	if page < 1 {
		page = 1
	}
	var resp struct {
		OK      bool          `json:"ok"`
		Error   string        `json:"error"`
		Replies []ReportReply `json:"replies"`
		HasMore bool          `json:"has_more"`
	}
	path := fmt.Sprintf("/api/v1/report-replies?page=%d", page)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return nil, false, err
	}
	if !resp.OK {
		return nil, false, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.Replies, resp.HasMore, nil
}

func (c *Client) Reminders(ctx context.Context, page int) ([]Reminder, bool, error) {
	if page < 1 {
		page = 1
	}
	var resp struct {
		OK        bool       `json:"ok"`
		Error     string     `json:"error"`
		Reminders []Reminder `json:"reminders"`
		HasMore   bool       `json:"has_more"`
	}
	path := fmt.Sprintf("/api/v1/reminders?page=%d", page)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return nil, false, err
	}
	if !resp.OK {
		return nil, false, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.Reminders, resp.HasMore, nil
}

func (c *Client) ReminderDelete(ctx context.Context, id int64) error {
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	path := fmt.Sprintf("/api/v1/reminders/%d/delete", id)
	if err := c.doMutateJSON(ctx, http.MethodPost, path, map[string]any{}, "", &resp); err != nil {
		return err
	}
	if !resp.OK {
		return &APIError{Status: 400, Message: resp.Error}
	}
	return nil
}

type HiddenBlocks struct {
	Usernames                      []string `json:"usernames"`
	Viewer                         string   `json:"viewer"`
	CommentBlocked                 string   `json:"comment_blocked"`
	CommentContent                 string   `json:"comment_content"`
	BlockContentPhraseOn           bool     `json:"block_content_phrase_on"`
	BlockContentPhrase             string   `json:"block_content_phrase"`
	BlockContentPhraseMainFeedOnly bool     `json:"block_content_phrase_main_feed_only"`
	BlockContentRegexOn            bool     `json:"block_content_regex_on"`
	BlockContentRegex              string   `json:"block_content_regex"`
	BlockContentRegexMainFeedOnly  bool     `json:"block_content_regex_main_feed_only"`
}

func (c *Client) HiddenBlocks(ctx context.Context) (HiddenBlocks, error) {
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		HiddenBlocks
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/blocks/hidden", nil, true, &resp); err != nil {
		return HiddenBlocks{}, err
	}
	if !resp.OK {
		return HiddenBlocks{}, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.HiddenBlocks, nil
}

func (c *Client) Blocks(ctx context.Context, page int) ([]BlockedUser, bool, error) {
	if page < 1 {
		page = 1
	}
	var resp struct {
		OK      bool          `json:"ok"`
		Error   string        `json:"error"`
		Users   []BlockedUser `json:"users"`
		HasMore bool          `json:"has_more"`
	}
	path := fmt.Sprintf("/api/v1/blocks?page=%d", page)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return nil, false, err
	}
	if !resp.OK {
		return nil, false, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.Users, resp.HasMore, nil
}

func (c *Client) BlockUser(ctx context.Context, username string) error {
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	if username == "" {
		return fmt.Errorf("username is required")
	}
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	path := fmt.Sprintf("/api/v1/users/%s/block", url.PathEscape(username))
	if err := c.doMutateJSON(ctx, http.MethodPost, path, map[string]any{"confirm": true}, "", &resp); err != nil {
		return err
	}
	if !resp.OK {
		return &APIError{Status: 400, Message: resp.Error}
	}
	return nil
}

func (c *Client) UnblockUser(ctx context.Context, username string) error {
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	if username == "" {
		return fmt.Errorf("username is required")
	}
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	path := fmt.Sprintf("/api/v1/users/%s/unblock", url.PathEscape(username))
	if err := c.doMutateJSON(ctx, http.MethodPost, path, map[string]any{}, "", &resp); err != nil {
		return err
	}
	if !resp.OK {
		return &APIError{Status: 400, Message: resp.Error}
	}
	return nil
}

func ValidateThoughtBody(body string) error {
	return validateBody(body, maxPostLength, "post")
}

func ValidateCommentBody(body string) error {
	return validateBody(body, maxCommentLength, "comment")
}

func validateBody(body string, maxLen int, what string) error {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" || trimmed == "." {
		return fmt.Errorf("write something first")
	}
	if utf8.RuneCountInString(body) > maxLen {
		return fmt.Errorf("%s is too long (max %d characters)", what, maxLen)
	}
	if countLinks(body) > maxLinksPerPost {
		return fmt.Errorf("a %s may contain at most %d links", what, maxLinksPerPost)
	}
	return nil
}

func countLinks(body string) int {
	n := 0
	type span struct{ start, end int }
	var mdSpans []span
	for _, loc := range mdLinkPattern.FindAllStringSubmatchIndex(body, -1) {
		if len(loc) >= 4 {
			n++
			mdSpans = append(mdSpans, span{loc[0], loc[1]})
		}
	}
	for _, loc := range bareURLPattern.FindAllStringIndex(body, -1) {
		overlaps := false
		for _, s := range mdSpans {
			if loc[0] < s.end && loc[1] > s.start {
				overlaps = true
				break
			}
		}
		if !overlaps {
			n++
		}
	}
	return n
}

func NewIdempotencyKey() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("cs3-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func (c *Client) WritingPrompt(ctx context.Context) (*WritingPrompt, error) {
	auto, _, err := c.WritingPromptState(ctx)
	return auto, err
}

func (c *Client) WritingPromptState(ctx context.Context) (auto *WritingPrompt, restorable *WritingPrompt, err error) {
	var resp WritingPromptResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/writing-prompt", nil, true, &resp); err != nil {
		return nil, nil, err
	}
	if !resp.OK {
		return nil, nil, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.Prompt, resp.Restorable, nil
}

func (c *Client) CreateGlobalPost(ctx context.Context, body, bodyColor, idempotencyKey string, promptReply bool, promptID int, toot bool) (Post, error) {
	payload := map[string]any{"body": body}
	if bodyColor != "" {
		payload["body_color"] = bodyColor
	}
	if promptReply && promptID > 0 {
		payload["prompt_reply"] = true
		payload["writing_prompt_id"] = promptID
	}
	if !toot {
		payload["toot"] = false
	}
	return c.createPost(ctx, "/api/v1/posts", payload, idempotencyKey)
}

func (c *Client) CreateWallPost(ctx context.Context, username, body, bodyColor, idempotencyKey string, toot bool) (Post, error) {
	username = strings.TrimSpace(username)
	if username == "" || strings.ContainsAny(username, "/\\?") {
		return Post{}, fmt.Errorf("invalid username")
	}
	payload := map[string]any{"body": body}
	if bodyColor != "" {
		payload["body_color"] = bodyColor
	}
	if !toot {
		payload["toot"] = false
	}
	path := "/api/v1/users/" + url.PathEscape(username) + "/wall"
	return c.createPost(ctx, path, payload, idempotencyKey)
}

func (c *Client) CreateClickPost(ctx context.Context, slug, body, bodyColor, idempotencyKey string) (Post, error) {
	slug = strings.TrimSpace(slug)
	if slug == "" || strings.ContainsAny(slug, "/\\?") {
		return Post{}, fmt.Errorf("invalid click slug")
	}
	payload := map[string]any{"body": body}
	if bodyColor != "" {
		payload["body_color"] = bodyColor
	}
	path := "/api/v1/clicks/" + url.PathEscape(slug) + "/posts"
	return c.createPost(ctx, path, payload, idempotencyKey)
}

func (c *Client) createPost(ctx context.Context, path string, payload map[string]any, idempotencyKey string) (Post, error) {
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Post  Post   `json:"post"`
	}
	err := c.doMutateJSON(ctx, http.MethodPost, path, payload, idempotencyKey, &resp)
	if err != nil {
		return Post{}, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not create post"
		}
		return Post{}, &APIError{Status: 422, Message: msg}
	}
	return resp.Post, nil
}

func (c *Client) UpdatePost(ctx context.Context, id, body string, bodyColor *string, reason, idempotencyKey string) (Post, error) {
	id = strings.TrimSpace(id)
	if id == "" || strings.ContainsAny(id, "/\\?") {
		return Post{}, fmt.Errorf("invalid post id")
	}
	payload := map[string]any{"body": body}
	if bodyColor != nil {
		payload["body_color"] = *bodyColor
	}
	if reason != "" {
		payload["reason"] = reason
	}
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Post  Post   `json:"post"`
	}
	path := "/api/v1/posts/" + url.PathEscape(id) + "/update"
	err := c.doMutateJSON(ctx, http.MethodPost, path, payload, idempotencyKey, &resp)
	if err != nil {
		return Post{}, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not update post"
		}
		return Post{}, &APIError{Status: 422, Message: msg}
	}
	return resp.Post, nil
}

func (c *Client) DeletePost(ctx context.Context, id, reason, idempotencyKey string) (hardWiped bool, err error) {
	id = strings.TrimSpace(id)
	if id == "" || strings.ContainsAny(id, "/\\?") {
		return false, fmt.Errorf("invalid post id")
	}
	payload := map[string]any{}
	if reason != "" {
		payload["reason"] = reason
	}
	var resp struct {
		OK        bool   `json:"ok"`
		Error     string `json:"error"`
		HardWiped bool   `json:"hard_wiped"`
	}
	path := "/api/v1/posts/" + url.PathEscape(id) + "/delete"
	err = c.doMutateJSON(ctx, http.MethodPost, path, payload, idempotencyKey, &resp)
	if err != nil {
		return false, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not delete post"
		}
		return false, &APIError{Status: 422, Message: msg}
	}
	return resp.HardWiped, nil
}

func (c *Client) MyPosts(ctx context.Context, page int) (MyPostsPage, error) {
	if page < 1 {
		page = 1
	}
	var resp struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Posts   []Post `json:"posts"`
		Page    int    `json:"page"`
		HasMore bool   `json:"has_more"`
	}
	path := fmt.Sprintf("/api/v1/me/posts?page=%d", page)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return MyPostsPage{}, err
	}
	if !resp.OK {
		return MyPostsPage{}, &APIError{Status: 400, Message: resp.Error}
	}
	return MyPostsPage{Posts: resp.Posts, Page: resp.Page, HasMore: resp.HasMore}, nil
}

func (c *Client) MyClicks(ctx context.Context) ([]Click, error) {
	var resp struct {
		OK     bool    `json:"ok"`
		Error  string  `json:"error"`
		Clicks []Click `json:"clicks"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/me/clicks", nil, true, &resp); err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, &APIError{Status: 400, Message: resp.Error}
	}
	return resp.Clicks, nil
}

// ListClicksPage is one directory section page (not_joined, joined, new, or starred).
type ListClicksPage struct {
	Clicks  []Click
	Page    int
	HasMore bool
	HasPrev bool
}

func (c *Client) ListClicks(ctx context.Context, section string, page int) (ListClicksPage, error) {
	if page < 1 {
		page = 1
	}
	section = strings.TrimSpace(section)
	if section != "not_joined" && section != "joined" && section != "new" && section != "starred" {
		return ListClicksPage{}, fmt.Errorf("section must be not_joined, joined, new, or starred")
	}
	var resp struct {
		OK      bool    `json:"ok"`
		Error   string  `json:"error"`
		Clicks  []Click `json:"clicks"`
		Page    int     `json:"page"`
		HasMore bool    `json:"has_more"`
		HasPrev bool    `json:"has_prev"`
	}
	path := fmt.Sprintf("/api/v1/clicks?section=%s&page=%d", url.QueryEscape(section), page)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return ListClicksPage{}, err
	}
	if !resp.OK {
		return ListClicksPage{}, &APIError{Status: 400, Message: resp.Error}
	}
	p := resp.Page
	if p < 1 {
		p = page
	}
	return ListClicksPage{
		Clicks:  resp.Clicks,
		Page:    p,
		HasMore: resp.HasMore,
		HasPrev: resp.HasPrev,
	}, nil
}

func (c *Client) RequestClickJoin(ctx context.Context, slug string) (already bool, err error) {
	slug = strings.TrimSpace(slug)
	if slug == "" || strings.ContainsAny(slug, "/\\?") {
		return false, fmt.Errorf("invalid click slug")
	}
	var resp struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Pending bool   `json:"pending"`
		Already bool   `json:"already"`
	}
	path := "/api/v1/clicks/" + url.PathEscape(slug) + "/join-request"
	if err := c.doMutateJSON(ctx, http.MethodPost, path, map[string]any{}, "", &resp); err != nil {
		return false, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not send join request"
		}
		return false, &APIError{Status: 422, Message: msg}
	}
	return resp.Already, nil
}

func (c *Client) CancelClickJoin(ctx context.Context, slug string) error {
	slug = strings.TrimSpace(slug)
	if slug == "" || strings.ContainsAny(slug, "/\\?") {
		return fmt.Errorf("invalid click slug")
	}
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	path := "/api/v1/clicks/" + url.PathEscape(slug) + "/join-request/cancel"
	if err := c.doMutateJSON(ctx, http.MethodPost, path, map[string]any{}, "", &resp); err != nil {
		return err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not cancel join request"
		}
		return &APIError{Status: 422, Message: msg}
	}
	return nil
}

func (c *Client) ClickMembers(ctx context.Context, slug string) (members []ClickMember, requests []ClickJoinRequest, canModerate bool, err error) {
	slug = strings.TrimSpace(slug)
	if slug == "" || strings.ContainsAny(slug, "/\\?") {
		return nil, nil, false, fmt.Errorf("invalid click slug")
	}
	var resp struct {
		OK           bool            `json:"ok"`
		Error        string          `json:"error"`
		Members      []ClickMember   `json:"members"`
		JoinRequests json.RawMessage `json:"join_requests"`
	}
	path := "/api/v1/clicks/" + url.PathEscape(slug) + "/members"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, true, &resp); err != nil {
		return nil, nil, false, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not load members"
		}
		return nil, nil, false, &APIError{Status: 400, Message: msg}
	}
	canModerate = resp.JoinRequests != nil
	if canModerate && len(resp.JoinRequests) > 0 && string(resp.JoinRequests) != "null" {
		if err := json.Unmarshal(resp.JoinRequests, &requests); err != nil {
			return nil, nil, false, err
		}
	}
	return resp.Members, requests, canModerate, nil
}

func (c *Client) AllowJoinRequest(ctx context.Context, id int) error {
	if id < 1 {
		return fmt.Errorf("invalid join request id")
	}
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	path := fmt.Sprintf("/api/v1/join-requests/%d/allow", id)
	if err := c.doMutateJSON(ctx, http.MethodPost, path, map[string]any{}, "", &resp); err != nil {
		return err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not allow request"
		}
		return &APIError{Status: 422, Message: msg}
	}
	return nil
}

func (c *Client) RejectJoinRequest(ctx context.Context, id int, reason string) error {
	if id < 1 {
		return fmt.Errorf("invalid join request id")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return fmt.Errorf("a reason is required")
	}
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	path := fmt.Sprintf("/api/v1/join-requests/%d/reject", id)
	if err := c.doMutateJSON(ctx, http.MethodPost, path, map[string]any{"reason": reason}, "", &resp); err != nil {
		return err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not reject request"
		}
		return &APIError{Status: 422, Message: msg}
	}
	return nil
}

func (c *Client) AllowAllJoinRequests(ctx context.Context, slug string) (allowed, skipped int, err error) {
	slug = strings.TrimSpace(slug)
	if slug == "" || strings.ContainsAny(slug, "/\\?") {
		return 0, 0, fmt.Errorf("invalid click slug")
	}
	var resp struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Allowed int    `json:"allowed"`
		Skipped int    `json:"skipped"`
	}
	path := "/api/v1/clicks/" + url.PathEscape(slug) + "/join-requests/allow-all"
	if err := c.doMutateJSON(ctx, http.MethodPost, path, map[string]any{}, "", &resp); err != nil {
		return 0, 0, err
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "could not approve join requests"
		}
		return 0, 0, &APIError{Status: 422, Message: msg}
	}
	return resp.Allowed, resp.Skipped, nil
}

func (c *Client) doMutateJSON(ctx context.Context, method, path string, body any, idempotencyKey string, out any) error {
	if idempotencyKey == "" {
		idempotencyKey = NewIdempotencyKey()
	}
	headers := map[string]string{
		"X-CS3-Client":    "cli",
		"Idempotency-Key": idempotencyKey,
	}
	const maxAttempts = 3
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			if err := sleepCtx(ctx, 750*time.Millisecond); err != nil {
				return err
			}
		}
		err := c.doJSONWithHeaders(ctx, method, path, body, true, headers, out)
		if err == nil {
			return nil
		}
		lastErr = err
		if !shouldRetryMutate(err) {
			return err
		}
	}
	return lastErr
}

// doMutateJSONNoRetry sends one mutate (still with Idempotency-Key). Use for chat sends.
func (c *Client) doMutateJSONNoRetry(ctx context.Context, method, path string, body any, idempotencyKey string, out any) error {
	if idempotencyKey == "" {
		idempotencyKey = NewIdempotencyKey()
	}
	headers := map[string]string{
		"X-CS3-Client":    "cli",
		"Idempotency-Key": idempotencyKey,
	}
	return c.doJSONWithHeaders(ctx, method, path, body, true, headers, out)
}

func shouldRetryMutate(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == 503 {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "timeout") ||
		strings.Contains(msg, "temporary") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "eof")
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, auth bool, out any) error {
	return c.doJSONWithHeaders(ctx, method, path, body, auth, nil, out)
}

func (c *Client) doJSONWithHeaders(ctx context.Context, method, path string, body any, auth bool, extra map[string]string, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("X-CS3-Timezone", LocalTimezone())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		if c.Token == "" {
			return &APIError{Status: 401, Message: "not logged in"}
		}
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	for k, v := range extra {
		if v != "" {
			req.Header.Set(k, v)
		}
	}

	res, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}

	var env struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &env)

	if res.StatusCode == 429 {
		msg := env.Error
		if msg == "" {
			msg = "Too many attempts. Please wait."
		}
		return &APIError{Status: 429, Message: msg}
	}
	if res.StatusCode >= 400 {
		msg := env.Error
		if msg == "" {
			msg = sanitizeErrorBody(raw)
		}
		if msg == "" {
			msg = "request failed"
		}
		return &APIError{Status: res.StatusCode, Message: msg}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func sanitizeErrorBody(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return ""
	}
	// Avoid dumping HTML / huge payloads into the terminal.
	if strings.HasPrefix(s, "<") || strings.Contains(strings.ToLower(s), "<html") {
		return "unexpected non-JSON error response"
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxErrorBody {
		return s[:maxErrorBody] + "…"
	}
	return s
}

// LocalTimezone returns an IANA timezone for X-CS3-Timezone (TZ env, /etc/localtime, or UTC).
func LocalTimezone() string {
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" && tz != ":" {
		if looksLikeIANATimezone(tz) {
			return tz
		}
	}
	link, err := os.Readlink("/etc/localtime")
	if err != nil {
		return "UTC"
	}
	link = filepath.ToSlash(link)
	const marker = "zoneinfo/"
	if i := strings.Index(link, marker); i >= 0 {
		tz := link[i+len(marker):]
		if looksLikeIANATimezone(tz) {
			return tz
		}
	}
	return "UTC"
}

func looksLikeIANATimezone(tz string) bool {
	if tz == "UTC" || tz == "GMT" {
		return true
	}
	if strings.ContainsAny(tz, " \\") || strings.HasPrefix(tz, ".") {
		return false
	}
	if !strings.Contains(tz, "/") {
		return false
	}
	if len(tz) > 64 {
		return false
	}
	return true
}
