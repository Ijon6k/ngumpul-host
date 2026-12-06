package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"ngumpul-host/backend/internal/config"
	"ngumpul-host/backend/internal/response"
)

// AccessService defines the required access operations for auth registration.
type AccessService interface {
	GetRegistrationMode(ctx context.Context) (string, error)
	ConsumeInvitationTx(ctx context.Context, tx pgx.Tx, rawToken string, applicantEmail string) error
}

// Handler handles user registration, authentication sessions, and profile updates.
type Handler struct {
	db     *pgxpool.Pool
	sm     *SessionManager
	cfg    *config.Config
	access AccessService
}

// NewHandler creates a new authentication handler.
func NewHandler(db *pgxpool.Pool, sm *SessionManager, cfg *config.Config, access AccessService) *Handler {
	return &Handler{
		db:     db,
		sm:     sm,
		cfg:    cfg,
		access: access,
	}
}

func (h *Handler) setSessionCookie(w http.ResponseWriter, sessionID string, expiresAt time.Time) {
	cookie := &http.Cookie{
		Name:     SessionCookieName,
		Value:    sessionID,
		Path:     "/",
		Expires:  expiresAt,
		HttpOnly: true,
		Secure:   h.cfg.SessionSecure,
		SameSite: http.SameSiteLaxMode,
	}
	http.SetCookie(w, cookie)
}

func (h *Handler) clearSessionCookie(w http.ResponseWriter) {
	cookie := &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   h.cfg.SessionSecure,
		SameSite: http.SameSiteLaxMode,
	}
	http.SetCookie(w, cookie)
}

var registerUsernameRegex = regexp.MustCompile(`^[a-zA-Z0-9_-]{3,30}$`)

// Register handles POST /api/auth/register
func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	var req RegisterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.Error(w, http.StatusBadRequest, "Invalid request payload")
		return
	}

	req.Username = strings.TrimSpace(strings.ToLower(req.Username))
	req.Email = strings.TrimSpace(strings.ToLower(req.Email))
	req.DisplayName = strings.TrimSpace(req.DisplayName)

	if !registerUsernameRegex.MatchString(req.Username) {
		response.Error(w, http.StatusBadRequest, "Username must be 3-30 characters and contain only letters, numbers, hyphens, or underscores")
		return
	}
	if _, err := mail.ParseAddress(req.Email); err != nil {
		response.Error(w, http.StatusBadRequest, "A valid email address is required")
		return
	}
	if len(req.Password) < 8 {
		response.Error(w, http.StatusBadRequest, "Password must be at least 8 characters")
		return
	}
	if len(req.DisplayName) > 128 {
		response.Error(w, http.StatusBadRequest, "Display name must be at most 128 characters")
		return
	}

	if req.DisplayName == "" {
		req.DisplayName = req.Username
	}

	// Check registration mode
	if h.access != nil {
		mode, err := h.access.GetRegistrationMode(r.Context())
		if err != nil {
			mode = "INVITE_ONLY"
		}

		if mode == "CLOSED" {
			response.Error(w, http.StatusForbidden, "Registration is currently closed on this host")
			return
		}

		if mode == "INVITE_ONLY" && strings.TrimSpace(req.InvitationToken) == "" {
			response.Error(w, http.StatusBadRequest, "An invitation token is required to register")
			return
		}
	}

	passHash, err := HashPassword(req.Password)
	if err != nil {
		response.Error(w, http.StatusInternalServerError, "Failed to process credentials")
		return
	}

	// Transaction for atomic invitation consumption + user registration
	tx, err := h.db.Begin(r.Context())
	if err != nil {
		response.Error(w, http.StatusInternalServerError, "Database error")
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	if h.access != nil && strings.TrimSpace(req.InvitationToken) != "" {
		if err := h.access.ConsumeInvitationTx(r.Context(), tx, req.InvitationToken, req.Email); err != nil {
			response.Error(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	var userID string
	err = tx.QueryRow(r.Context(), `
		INSERT INTO users (username, email, password_hash, display_name, role, status)
		VALUES ($1, $2, $3, $4, 'USER', 'ACTIVE')
		RETURNING id
	`, req.Username, req.Email, passHash, req.DisplayName).Scan(&userID)
	if err != nil {
		if strings.Contains(err.Error(), "users_username_key") {
			response.Error(w, http.StatusConflict, "Username already taken")
			return
		}
		if strings.Contains(err.Error(), "users_email_key") {
			response.Error(w, http.StatusConflict, "Email already registered")
			return
		}
		response.Error(w, http.StatusInternalServerError, "Could not register account")
		return
	}

	// Create activity event: MEMBER_JOINED
	_, _ = tx.Exec(r.Context(), `
		INSERT INTO activities (actor_id, type, metadata, visibility)
		VALUES ($1, 'MEMBER_JOINED', $2, 'PUBLIC')
	`, userID, map[string]string{
		"title":   req.DisplayName + " joined Ngumpul",
		"message": "Welcome " + req.DisplayName + " to the community",
	})

	if err := tx.Commit(r.Context()); err != nil {
		response.Error(w, http.StatusInternalServerError, "Failed to commit user registration")
		return
	}

	// Create session
	session, err := h.sm.CreateSession(r.Context(), userID)
	if err != nil {
		response.Error(w, http.StatusInternalServerError, "Account created, but session could not be initialized")
		return
	}

	h.setSessionCookie(w, session.ID, session.ExpiresAt)

	user, _ := h.sm.GetUserBySession(r.Context(), session.ID)
	response.JSON(w, http.StatusCreated, map[string]any{
		"message": "Account created successfully",
		"user":    user,
	})
}

// Login handles POST /api/auth/login
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	var req LoginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.Error(w, http.StatusBadRequest, "Invalid request payload")
		return
	}

	req.EmailOrUsername = strings.TrimSpace(strings.ToLower(req.EmailOrUsername))
	if req.EmailOrUsername == "" || req.Password == "" {
		response.Error(w, http.StatusBadRequest, "Email/username and password are required")
		return
	}

	var u User
	var passHash string
	err := h.db.QueryRow(r.Context(), `
		SELECT id, username, email, password_hash, display_name, avatar_url, bio, role, status, email_verified, created_at
		FROM users
		WHERE LOWER(username) = $1 OR LOWER(email) = $1
	`, req.EmailOrUsername).Scan(
		&u.ID, &u.Username, &u.Email, &passHash, &u.DisplayName, &u.AvatarURL, &u.Bio,
		&u.Role, &u.Status, &u.EmailVerified, &u.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			response.Error(w, http.StatusUnauthorized, "Invalid credentials")
			return
		}
		response.Error(w, http.StatusInternalServerError, "Authentication error")
		return
	}

	if u.Status == "SUSPENDED" {
		response.Error(w, http.StatusForbidden, "This account is suspended")
		return
	}

	valid, err := VerifyPassword(req.Password, passHash)
	if err != nil || !valid {
		response.Error(w, http.StatusUnauthorized, "Invalid credentials")
		return
	}

	session, err := h.sm.CreateSession(r.Context(), u.ID)
	if err != nil {
		response.Error(w, http.StatusInternalServerError, "Could not create session")
		return
	}

	h.setSessionCookie(w, session.ID, session.ExpiresAt)
	response.JSON(w, http.StatusOK, map[string]any{
		"message": "Login successful",
		"user":    u,
	})
}

// Logout handles POST /api/auth/logout
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(SessionCookieName); err == nil && cookie.Value != "" {
		_ = h.sm.DeleteSession(r.Context(), cookie.Value)
	}
	h.clearSessionCookie(w)
	response.JSON(w, http.StatusOK, map[string]string{"message": "Logged out successfully"})
}

// Me handles GET /api/me
func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	if user == nil {
		response.JSON(w, http.StatusOK, map[string]any{"user": nil})
		return
	}
	response.JSON(w, http.StatusOK, map[string]any{"user": user})
}

// UpdateProfile handles PATCH /api/me
func (h *Handler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	if user == nil {
		response.Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	var req UpdateProfileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.Error(w, http.StatusBadRequest, "Invalid request payload")
		return
	}

	if strings.TrimSpace(req.DisplayName) != "" {
		dn := strings.TrimSpace(req.DisplayName)
		if len(dn) > 128 {
			response.Error(w, http.StatusBadRequest, "Display name must be at most 128 characters")
			return
		}
		user.DisplayName = dn
	}
	bio := strings.TrimSpace(req.Bio)
	if len(bio) > 1000 {
		response.Error(w, http.StatusBadRequest, "Bio must be at most 1000 characters")
		return
	}
	user.Bio = bio
	if req.AvatarURL != "" {
		avatar := strings.TrimSpace(req.AvatarURL)
		if len(avatar) > 512 {
			response.Error(w, http.StatusBadRequest, "Avatar URL is too long")
			return
		}
		user.AvatarURL = avatar
	}

	_, err := h.db.Exec(r.Context(), `
		UPDATE users
		SET display_name = $1, bio = $2, avatar_url = $3, updated_at = NOW()
		WHERE id = $4
	`, user.DisplayName, user.Bio, user.AvatarURL, user.ID)
	if err != nil {
		response.Error(w, http.StatusInternalServerError, "Failed to update profile")
		return
	}

	response.JSON(w, http.StatusOK, map[string]any{
		"message": "Profile updated",
		"user":    user,
	})
}
