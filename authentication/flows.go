package authentication

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/mailer"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
)

const (
	// DefaultVerifyPath is the default path for email verification links.
	DefaultVerifyPath = "/verify-email"

	// DefaultResetPath is the default path for password reset links.
	DefaultResetPath = "/reset-password"

	// DefaultVerifyTTL is the default lifetime of email verification tokens.
	DefaultVerifyTTL = 24 * time.Hour

	// DefaultResetTTL is the default lifetime of password reset tokens.
	DefaultResetTTL = 1 * time.Hour

	// FlowEmailJobKind is the jobs kind used when FlowService dispatches emails
	// asynchronously through a *jobs.Queue.
	FlowEmailJobKind = "gocake.auth.send_email"
)

var (
	// ErrMissingTokenStore is returned when FlowService has no TokenStore.
	ErrMissingTokenStore = errors.New("authentication: TokenStore is required")

	// ErrMissingUserAdapter is returned when FlowService has no FlowUserAdapter.
	ErrMissingUserAdapter = errors.New("authentication: FlowUserAdapter is required")

	// ErrMissingMailer is returned when FlowService has no Mailer, Transport, or Queue.
	ErrMissingMailer = errors.New("authentication: Mailer, Transport, or Queue is required")

	// ErrMissingBaseURL is returned when no BaseURL, routing.FullBaseURL, or
	// App.fullBaseUrl is configured for generating verification or reset links.
	ErrMissingBaseURL = errors.New("authentication: base URL is required (configure FlowConfig.BaseURL, routing.SetFullBaseURL, or App.fullBaseUrl)")

	// ErrInvalidBaseURL is returned when the configured BaseURL is not a valid
	// http(s) origin URL without query string, fragment, or userinfo.
	ErrInvalidBaseURL = errors.New("authentication: base URL must be an absolute http(s) URL without query, fragment, or userinfo")

	// ErrInvalidEmail is returned when an email address is empty or malformed.
	ErrInvalidEmail = errors.New("authentication: email address is required")

	// ErrInvalidPassword is returned when a new password violates password policy.
	ErrInvalidPassword = errors.New("authentication: password does not meet policy requirements")
)

// FlowUser holds the minimal user fields required by FlowService.
type FlowUser struct {
	ID            string
	Email         string
	EmailVerified bool
}

// FlowUserAdapter connects FlowService to an application's user persistence.
type FlowUserAdapter interface {
	FindUserByEmail(ctx context.Context, email string) (*FlowUser, error)
	FindUserByID(ctx context.Context, userID string) (*FlowUser, error)
	MarkEmailVerified(ctx context.Context, userID string) error
	UpdatePasswordHash(ctx context.Context, userID, passwordHash string) error
}

// ORMFlowUserConfig configures NewORMFlowUserAdapter. Zero fields auto-detect
// standard column names from the entity type E.
type ORMFlowUserConfig struct {
	IDField       string
	EmailField    string
	PasswordField string
	VerifiedField string
}

type ormFlowUserAdapter[E any] struct {
	table         *orm.Table[E]
	idField       string
	emailField    string
	passwordField string
	verifiedField string
}

// NewORMFlowUserAdapter returns a FlowUserAdapter backed by an ORM table.
// It panics if table is nil.
func NewORMFlowUserAdapter[E any](table *orm.Table[E], cfg ORMFlowUserConfig) FlowUserAdapter {
	if table == nil {
		panic("authentication: NewORMFlowUserAdapter requires a non-nil table")
	}
	probe := new(E)
	idField := cfg.IDField
	if idField == "" {
		if pk := table.PrimaryKey(); len(pk) > 0 && pk[0] != "" {
			idField = pk[0]
		} else {
			idField = "id"
		}
	}
	emailField := cfg.EmailField
	if emailField == "" {
		emailField = "email"
	}
	passwordField := cfg.PasswordField
	if passwordField == "" {
		if orm.HasColumn(probe, "password_hash") {
			passwordField = "password_hash"
		} else {
			passwordField = "password"
		}
	}
	verifiedField := cfg.VerifiedField
	if verifiedField == "" {
		switch {
		case orm.HasColumn(probe, "email_verified_at"):
			verifiedField = "email_verified_at"
		case orm.HasColumn(probe, "email_verified"):
			verifiedField = "email_verified"
		default:
			verifiedField = "verified"
		}
	}
	return &ormFlowUserAdapter[E]{
		table:         table,
		idField:       idField,
		emailField:    emailField,
		passwordField: passwordField,
		verifiedField: verifiedField,
	}
}

func (a *ormFlowUserAdapter[E]) FindUserByEmail(ctx context.Context, email string) (*FlowUser, error) {
	e, err := a.table.Find().Where(map[string]any{a.table.AliasField(a.emailField): email}).First(ctx)
	if err != nil || e == nil {
		return nil, err
	}
	return a.toFlowUser(e), nil
}

func (a *ormFlowUserAdapter[E]) FindUserByID(ctx context.Context, userID string) (*FlowUser, error) {
	e, err := a.table.Find().Where(map[string]any{a.table.AliasField(a.idField): userID}).First(ctx)
	if err != nil || e == nil {
		return nil, err
	}
	return a.toFlowUser(e), nil
}

func (a *ormFlowUserAdapter[E]) MarkEmailVerified(ctx context.Context, userID string) error {
	val, err := a.verifiedValue()
	if err != nil {
		return err
	}
	_, err = a.table.UpdateAll(ctx, map[string]any{a.verifiedField: val}, map[string]any{a.idField: userID})
	return err
}

func (a *ormFlowUserAdapter[E]) UpdatePasswordHash(ctx context.Context, userID, passwordHash string) error {
	_, err := a.table.UpdateAll(ctx, map[string]any{a.passwordField: passwordHash}, map[string]any{a.idField: userID})
	return err
}

func (a *ormFlowUserAdapter[E]) toFlowUser(e *E) *FlowUser {
	idVal, _ := orm.ColumnValue(e, a.idField)
	emailVal, _ := orm.ColumnValue(e, a.emailField)
	emailStr, _ := emailVal.(string)
	return &FlowUser{
		ID:            credential(idVal),
		Email:         emailStr,
		EmailVerified: extractVerifiedFlag(e, a.verifiedField),
	}
}

func (a *ormFlowUserAdapter[E]) verifiedValue() (any, error) {
	ft, ok := orm.ColumnType(new(E), a.verifiedField)
	if !ok {
		return nil, fmt.Errorf("authentication: user entity has no verified column %q", a.verifiedField)
	}
	if ft == reflect.TypeFor[time.Time]() {
		return time.Now().UTC(), nil
	}
	switch ft.Kind() {
	case reflect.Bool:
		return true, nil
	case reflect.String:
		return time.Now().UTC().Format(time.RFC3339), nil
	default:
		return nil, fmt.Errorf("authentication: unsupported verified column type %s for %q", ft.String(), a.verifiedField)
	}
}

func extractVerifiedFlag(entity any, field string) bool {
	v, ok := orm.ColumnValue(entity, field)
	if !ok || v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case *bool:
		return x != nil && *x
	case time.Time:
		return !x.IsZero()
	case *time.Time:
		return x != nil && !x.IsZero()
	case string:
		return x != ""
	default:
		return false
	}
}

// SessionInvalidator revokes active sessions for a user after a password reset.
type SessionInvalidator interface {
	InvalidateUserSessions(ctx context.Context, userID string) error
}

// SessionInvalidatorFunc adapts a function into a SessionInvalidator.
type SessionInvalidatorFunc func(ctx context.Context, userID string) error

// InvalidateUserSessions implements SessionInvalidator.
func (f SessionInvalidatorFunc) InvalidateUserSessions(ctx context.Context, userID string) error {
	return f(ctx, userID)
}

// FlowEmailPayload is the JSON job payload queued when FlowService uses a
// *jobs.Queue for asynchronous email delivery.
type FlowEmailPayload struct {
	To       string `json:"to"`
	Subject  string `json:"subject"`
	TextBody string `json:"text_body"`
	HTMLBody string `json:"html_body,omitempty"`
}

// FlowConfig configures a FlowService.
type FlowConfig struct {
	Tokens             *TokenStore
	Users              FlowUserAdapter
	PasswordHasher     PasswordHasher
	PasswordMinLength  int
	PasswordValidator  func(password string) error
	SessionInvalidator SessionInvalidator

	Mailer    *mailer.Mailer
	Transport mailer.Transport
	FromEmail string
	FromName  string

	Queue    *jobs.Queue
	JobQueue string

	// BaseURL overrides routing.FullBaseURL() and App.fullBaseUrl when set.
	// Request Host headers are never read.
	BaseURL string

	VerifyPath string
	ResetPath  string
	VerifyTTL  time.Duration
	ResetTTL   time.Duration

	VerifySubject      string
	ResetSubject       string
	VerifyEmailBuilder func(email, link, rawToken string) (subject, textBody, htmlBody string)
	ResetEmailBuilder  func(email, link, rawToken string) (subject, textBody, htmlBody string)

	// Logger receives diagnostic errors (such as post-lookup recipient, token,
	// or delivery failures suppressed during RequestPasswordReset to prevent
	// account enumeration). When nil, suppressed errors are not logged.
	Logger *slog.Logger
}

// FlowService orchestrates email verification and password reset flows with
// hashed single-use tokens, strict BaseURL enforcement, anti-enumeration on
// password reset requests, optional jobs-backed async delivery, and session
// invalidation on password reset completion.
type FlowService struct {
	config     FlowConfig
	hasher     PasswordHasher
	verifyPath string
	resetPath  string
	verifyTTL  time.Duration
	resetTTL   time.Duration
	mailerMu   sync.Mutex
}

// NewFlowService constructs a FlowService with defaults applied.
func NewFlowService(cfg FlowConfig) *FlowService {
	hasher := cfg.PasswordHasher
	if hasher == nil {
		hasher = DefaultPasswordHasher{}
	}
	verifyPath := cfg.VerifyPath
	if verifyPath == "" {
		verifyPath = DefaultVerifyPath
	}
	resetPath := cfg.ResetPath
	if resetPath == "" {
		resetPath = DefaultResetPath
	}
	verifyTTL := cfg.VerifyTTL
	if verifyTTL <= 0 {
		verifyTTL = DefaultVerifyTTL
	}
	resetTTL := cfg.ResetTTL
	if resetTTL <= 0 {
		resetTTL = DefaultResetTTL
	}
	if cfg.VerifySubject == "" {
		cfg.VerifySubject = "Verify your email address"
	}
	if cfg.ResetSubject == "" {
		cfg.ResetSubject = "Reset your password"
	}
	return &FlowService{
		config:     cfg,
		hasher:     hasher,
		verifyPath: normalizeFlowPath(verifyPath),
		resetPath:  normalizeFlowPath(resetPath),
		verifyTTL:  verifyTTL,
		resetTTL:   resetTTL,
	}
}

// RequestEmailVerification issues a single-use email_verify token for userID
// and dispatches a verification email containing BaseURL + VerifyPath + "?token=" + rawToken.
func (s *FlowService) RequestEmailVerification(ctx context.Context, userID, email string) error {
	if err := s.requireDependencies(true); err != nil {
		return err
	}
	if userID == "" {
		return errors.New("authentication: userID must not be empty")
	}
	baseURL, err := s.resolveBaseURL()
	if err != nil {
		return err
	}

	email = strings.TrimSpace(email)
	if email == "" {
		user, findErr := s.config.Users.FindUserByID(ctx, userID)
		if findErr != nil {
			return findErr
		}
		if user != nil {
			email = strings.TrimSpace(user.Email)
		}
	}
	if err := validateRecipientEmail(email); err != nil {
		return err
	}

	rawToken, _, err := s.config.Tokens.Issue(ctx, userID, TokenPurposeEmailVerify, s.verifyTTL, map[string]any{
		"email": email,
	})
	if err != nil {
		return err
	}

	link, err := buildFlowLink(baseURL, s.verifyPath, rawToken)
	if err != nil {
		return err
	}

	payload := s.buildVerificationEmail(email, link, rawToken)
	return s.dispatchEmail(ctx, payload)
}

// ConfirmEmailVerification atomically consumes a single-use email_verify token,
// verifies the token is bound to the user's current email address, marks the
// user's email verified, and revokes any remaining verification tokens for that
// user.
func (s *FlowService) ConfirmEmailVerification(ctx context.Context, rawToken string) error {
	if err := s.requireDependencies(false); err != nil {
		return err
	}
	tok, err := s.config.Tokens.Consume(ctx, TokenPurposeEmailVerify, rawToken)
	if err != nil {
		return err
	}
	tokenEmail, _ := tok.Metadata["email"].(string)
	tokenEmail = strings.TrimSpace(tokenEmail)
	if tokenEmail == "" {
		return ErrInvalidOrExpiredToken
	}
	user, err := s.config.Users.FindUserByID(ctx, tok.UserID)
	if err != nil {
		return err
	}
	if user == nil || !strings.EqualFold(tokenEmail, strings.TrimSpace(user.Email)) {
		return ErrInvalidOrExpiredToken
	}
	if err := s.config.Users.MarkEmailVerified(ctx, tok.UserID); err != nil {
		return err
	}
	return s.config.Tokens.RevokeForUser(ctx, tok.UserID, TokenPurposeEmailVerify)
}

// RequestPasswordReset looks up email and, when found, issues a password_reset
// token and dispatches a reset email containing BaseURL + ResetPath + "?token=" + rawToken.
// To prevent account enumeration, it runs dummy work when email does not exist,
// logs post-lookup recipient, token, or delivery failures via FlowConfig.Logger,
// and returns the same neutral nil result whether or not the account exists.
func (s *FlowService) RequestPasswordReset(ctx context.Context, email string) error {
	if err := s.requireDependencies(true); err != nil {
		return err
	}
	baseURL, err := s.resolveBaseURL()
	if err != nil {
		return err
	}
	email = strings.TrimSpace(email)
	if email == "" {
		return ErrInvalidEmail
	}

	user, err := s.config.Users.FindUserByEmail(ctx, email)
	if err != nil {
		return err
	}

	if user == nil {
		// Perform dummy work only when the account does not exist so the
		// missing-user branch equalizes work with a real reset request.
		s.runResetDummyWork(baseURL, email)
		return nil
	}

	to := strings.TrimSpace(user.Email)
	if to == "" {
		to = email
	}
	if err := validateRecipientEmail(to); err != nil {
		s.logError(ctx, "authentication: password reset skipped due to invalid recipient email",
			slog.String("user_id", user.ID),
			slog.Any("error", err),
		)
		return nil
	}

	rawToken, _, err := s.config.Tokens.Issue(ctx, user.ID, TokenPurposePasswordReset, s.resetTTL, map[string]any{
		"email": to,
	})
	if err != nil {
		s.logError(ctx, "authentication: password reset token issuance failed",
			slog.String("user_id", user.ID),
			slog.Any("error", err),
		)
		return nil
	}

	link, err := buildFlowLink(baseURL, s.resetPath, rawToken)
	if err != nil {
		s.logError(ctx, "authentication: password reset link generation failed",
			slog.String("user_id", user.ID),
			slog.Any("error", err),
		)
		return nil
	}

	payload := s.buildResetEmail(to, link, rawToken)
	if err := s.dispatchEmail(ctx, payload); err != nil {
		s.logError(ctx, "authentication: password reset email dispatch failed",
			slog.String("user_id", user.ID),
			slog.Any("error", err),
		)
		return nil
	}
	return nil
}

// CompletePasswordReset validates newPassword, atomically consumes the
// single-use password_reset token (returning ErrInvalidOrExpiredToken on reuse,
// expiry, tampering, or wrong purpose), hashes newPassword via PasswordHasher,
// updates the user's password hash, revokes all active tokens (API, email
// verification, and password reset) for the user, and invokes SessionInvalidator
// when configured.
func (s *FlowService) CompletePasswordReset(ctx context.Context, rawToken, newPassword string) error {
	if err := s.requireDependencies(false); err != nil {
		return err
	}
	if err := s.validateNewPassword(newPassword); err != nil {
		return err
	}

	tok, err := s.config.Tokens.Consume(ctx, TokenPurposePasswordReset, rawToken)
	if err != nil {
		return err
	}

	hash, err := s.hasher.Hash(newPassword)
	if err != nil {
		return err
	}
	if err := s.config.Users.UpdatePasswordHash(ctx, tok.UserID, hash); err != nil {
		return err
	}
	if err := s.config.Tokens.RevokeForUser(ctx, tok.UserID, ""); err != nil {
		return err
	}
	if s.config.SessionInvalidator != nil {
		if err := s.config.SessionInvalidator.InvalidateUserSessions(ctx, tok.UserID); err != nil {
			return err
		}
	}
	return nil
}

// RegisterEmailJob registers FlowEmailJobKind ("gocake.auth.send_email") on
// reg so a jobs.Worker delivers emails queued by FlowService.
func (s *FlowService) RegisterEmailJob(reg *jobs.Registry) {
	if s == nil {
		panic("authentication: RegisterEmailJob requires a non-nil FlowService")
	}
	RegisterFlowEmailJob(reg, s.deliverEmail)
}

// RegisterFlowEmailJob registers FlowEmailJobKind ("gocake.auth.send_email") on
// reg with a custom delivery function.
func RegisterFlowEmailJob(reg *jobs.Registry, deliver func(ctx context.Context, payload FlowEmailPayload) error) {
	if deliver == nil {
		panic("authentication: RegisterFlowEmailJob requires a non-nil delivery function")
	}
	jobs.Register(reg, FlowEmailJobKind, deliver)
}

func (s *FlowService) requireDependencies(needDelivery bool) error {
	if s == nil || s.config.Tokens == nil {
		return ErrMissingTokenStore
	}
	if s.config.Users == nil {
		return ErrMissingUserAdapter
	}
	if needDelivery && s.config.Queue == nil && s.config.Transport == nil && s.config.Mailer == nil {
		return ErrMissingMailer
	}
	return nil
}

func (s *FlowService) resolveBaseURL() (string, error) {
	raw := strings.TrimSpace(s.config.BaseURL)
	if raw == "" {
		raw = strings.TrimSpace(routing.FullBaseURL())
	}
	if raw == "" {
		if cfgBase, ok := core.AppConfig().Read("App.fullBaseUrl").(string); ok {
			raw = strings.TrimSpace(cfgBase)
		}
	}
	if raw == "" {
		return "", ErrMissingBaseURL
	}
	raw = strings.TrimRight(raw, "/")
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidBaseURL, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("%w: %q", ErrInvalidBaseURL, raw)
	}
	return raw, nil
}

func (s *FlowService) validateNewPassword(password string) error {
	if strings.TrimSpace(password) == "" {
		return ErrInvalidPassword
	}
	if s.config.PasswordMinLength > 0 && utf8.RuneCountInString(password) < s.config.PasswordMinLength {
		return fmt.Errorf("%w: minimum length is %d characters", ErrInvalidPassword, s.config.PasswordMinLength)
	}
	switch h := s.hasher.(type) {
	case DefaultPasswordHasher:
		if len(password) > 72 {
			return ErrPasswordTooLong
		}
	case *DefaultPasswordHasher:
		if h != nil && len(password) > 72 {
			return ErrPasswordTooLong
		}
	}
	if s.config.PasswordValidator != nil {
		return s.config.PasswordValidator(password)
	}
	return nil
}

func (s *FlowService) logError(ctx context.Context, msg string, attrs ...any) {
	if s.config.Logger != nil {
		s.config.Logger.ErrorContext(ctx, msg, attrs...)
	}
}

func (s *FlowService) runResetDummyWork(baseURL, email string) {
	var rawBytes [tokenRawBytes]byte
	_, _ = rand.Read(rawBytes[:])
	dummyRaw := base64.RawURLEncoding.EncodeToString(rawBytes[:])
	sum := sha256.Sum256([]byte(dummyRaw))
	_ = hex.EncodeToString(sum[:])
	if link, err := buildFlowLink(baseURL, s.resetPath, dummyRaw); err == nil {
		_ = s.buildResetEmail(email, link, dummyRaw)
	}
	s.hasher.Check("gocake: password reset dummy", dummyHash(s.hasher))
}

func (s *FlowService) buildVerificationEmail(email, link, rawToken string) FlowEmailPayload {
	if s.config.VerifyEmailBuilder != nil {
		subj, textBody, htmlBody := s.config.VerifyEmailBuilder(email, link, rawToken)
		return FlowEmailPayload{To: email, Subject: subj, TextBody: textBody, HTMLBody: htmlBody}
	}
	return FlowEmailPayload{
		To:       email,
		Subject:  s.config.VerifySubject,
		TextBody: "Verify your email address by opening the following link:\n\n" + link,
	}
}

func (s *FlowService) buildResetEmail(email, link, rawToken string) FlowEmailPayload {
	if s.config.ResetEmailBuilder != nil {
		subj, textBody, htmlBody := s.config.ResetEmailBuilder(email, link, rawToken)
		return FlowEmailPayload{To: email, Subject: subj, TextBody: textBody, HTMLBody: htmlBody}
	}
	return FlowEmailPayload{
		To:       email,
		Subject:  s.config.ResetSubject,
		TextBody: "Reset your password by opening the following link:\n\n" + link,
	}
}

func (s *FlowService) dispatchEmail(ctx context.Context, payload FlowEmailPayload) error {
	if s.config.Queue != nil {
		var opts []jobs.EnqueueOption
		if s.config.JobQueue != "" {
			opts = append(opts, jobs.WithQueue(s.config.JobQueue))
		}
		_, err := s.config.Queue.Enqueue(ctx, FlowEmailJobKind, payload, opts...)
		return err
	}
	return s.deliverEmail(ctx, payload)
}

func (s *FlowService) deliverEmail(ctx context.Context, payload FlowEmailPayload) error {
	if s.config.Mailer == nil && s.config.Transport == nil {
		return ErrMissingMailer
	}
	if err := validateRecipientEmail(payload.To); err != nil {
		return err
	}

	if s.config.Mailer != nil {
		return s.deliverWithMailer(ctx, payload)
	}

	m, err := mailer.New()
	if err != nil {
		return err
	}
	if _, err := m.SetTransport(s.config.Transport); err != nil {
		return err
	}
	return s.sendPreparedMailer(ctx, m, payload)
}

func (s *FlowService) deliverWithMailer(ctx context.Context, payload FlowEmailPayload) error {
	s.mailerMu.Lock()
	defer s.mailerMu.Unlock()

	m := s.config.Mailer
	origMsg := m.GetMessage().Clone()
	defer m.SetMessage(origMsg)

	_, trErr := m.GetTransport()
	if errors.Is(trErr, mailer.ErrMissingTransport) && s.config.Transport != nil {
		fresh, err := mailer.New()
		if err != nil {
			return err
		}
		if _, err := fresh.SetTransport(s.config.Transport); err != nil {
			return err
		}
		for email, name := range origMsg.GetFrom() {
			if _, err := fresh.SetFrom(email, name); err != nil {
				return err
			}
		}
		return s.sendPreparedMailer(ctx, fresh, payload)
	}

	if errors.Is(trErr, mailer.ErrMissingTransport) {
		// Support Mailer configured with SetDeliverFunc for unit testing.
		if err := s.prepareMailerMessage(m, payload); err != nil {
			return err
		}
		_, err := m.Send(ctx, "", nil, nil)
		return err
	}

	return s.sendPreparedMailer(ctx, m, payload)
}

func (s *FlowService) prepareMailerMessage(m *mailer.Mailer, payload FlowEmailPayload) error {
	if s.config.FromEmail != "" {
		if s.config.FromName != "" {
			if _, err := m.SetFrom(s.config.FromEmail, s.config.FromName); err != nil {
				return err
			}
		} else {
			if _, err := m.SetFrom(s.config.FromEmail); err != nil {
				return err
			}
		}
	}
	if _, err := m.SetTo(payload.To); err != nil {
		return err
	}
	m.SetSubject(payload.Subject)
	if payload.HTMLBody != "" {
		if _, err := m.SetEmailFormat(mailer.MessageBoth); err != nil {
			return err
		}
		if _, err := m.SetBodyHtml(payload.HTMLBody); err != nil {
			return err
		}
	}
	if payload.TextBody != "" {
		if _, err := m.SetBodyText(payload.TextBody); err != nil {
			return err
		}
	}
	return nil
}

func (s *FlowService) sendPreparedMailer(ctx context.Context, m *mailer.Mailer, payload FlowEmailPayload) error {
	if err := s.prepareMailerMessage(m, payload); err != nil {
		return err
	}
	if payload.HTMLBody != "" && m.ViewBuilder().Template() == "" {
		tr, err := m.GetTransport()
		if err != nil {
			return err
		}
		_, err = tr.Send(ctx, m.GetMessage())
		return err
	}
	_, err := m.Deliver(ctx, payload.TextBody)
	return err
}

func validateRecipientEmail(email string) error {
	if strings.TrimSpace(email) == "" || strings.ContainsAny(email, "\r\n") {
		return ErrInvalidEmail
	}
	msg, err := mailer.NewMessage()
	if err != nil {
		return err
	}
	if _, err := msg.SetTo(email); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidEmail, err)
	}
	return nil
}

func normalizeFlowPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		return "/" + p
	}
	return p
}

func buildFlowLink(baseURL, path, rawToken string) (string, error) {
	u, err := url.Parse(baseURL + normalizeFlowPath(path))
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("token", rawToken)
	u.RawQuery = q.Encode()
	return u.String(), nil
}
