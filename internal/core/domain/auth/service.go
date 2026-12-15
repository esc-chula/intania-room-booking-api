package auth

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/core/domain/user"
)

const TokenLifetime = time.Hour

var (
	ErrInvalidInput     = errors.New("invalid input")
	ErrIneligible       = errors.New("Google account is not eligible")
	ErrIdentityConflict = errors.New("email and student ID belong to different users")
	ErrNotFound         = errors.New("user not found")
	ErrUnauthorized     = errors.New("invalid credentials or token")
)

type service struct {
	repository    UserRepository
	tokens        Tokens
	allowedDomain string
	allowedSuffix string
}

var _ Service = (*service)(nil)

func New(repository UserRepository, tokens Tokens, allowedDomain, allowedSuffix string) Service {
	return &service{repository: repository, tokens: tokens, allowedDomain: allowedDomain, allowedSuffix: allowedSuffix}
}

func EligibleGoogleEmail(email, hostedDomain string, verified bool, allowedDomain, allowedSuffix string) bool {
	if !verified || !strings.EqualFold(hostedDomain, allowedDomain) {
		return false
	}
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" || !strings.EqualFold(domain, allowedDomain) || !strings.HasSuffix(local, allowedSuffix) {
		return false
	}
	address, err := mail.ParseAddress(email)
	return err == nil && address.Address == email && len(email) <= 254
}

func (s *service) SignInGoogle(ctx context.Context, identity GoogleIdentity) (Result, error) {
	if identity.Subject == "" || !EligibleGoogleEmail(identity.Email, identity.HostedDomain, identity.EmailVerified, s.allowedDomain, s.allowedSuffix) {
		return Result{}, ErrIneligible
	}
	email := strings.ToLower(identity.Email)
	local, _, _ := strings.Cut(email, "@")
	studentID := ""
	if numericStudentID(local) {
		studentID = local
	}
	u, err := s.repository.ResolveGoogleUser(ctx, email, studentID, strings.TrimSpace(identity.FirstName), strings.TrimSpace(identity.LastName))
	if err != nil {
		return Result{}, err
	}
	if !u.Active {
		return Result{}, ErrUnauthorized
	}
	return s.result(u)
}

func numericStudentID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (s *service) Authenticate(ctx context.Context, token string) (user.User, error) {
	id, err := s.tokens.Verify(token)
	if err != nil {
		return user.User{}, ErrUnauthorized
	}
	u, err := s.repository.FindUserByID(ctx, id)
	if errors.Is(err, ErrNotFound) || err == nil && !u.Active {
		return user.User{}, ErrUnauthorized
	}
	return u, err
}

func (s *service) result(u user.User) (Result, error) {
	token, err := s.tokens.Issue(u.ID)
	if err != nil {
		return Result{}, err
	}
	return Result{AccessToken: token, TokenType: "Bearer", ExpiresIn: int(TokenLifetime.Seconds()), User: u}, nil
}

// ParseStudentIDs validates the entire list before the bootstrap command writes anything.
func ParseStudentIDs(raw, suffix string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	seen := make(map[string]bool)
	var ids []string
	for part := range strings.SplitSeq(raw, ",") {
		id := strings.TrimSpace(part)
		if !numericStudentID(id) || !strings.HasSuffix(id, suffix) {
			return nil, ErrInvalidInput
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// BootstrapUsers persists validated IDs with one of the two privileged roles.
func BootstrapUsers(ctx context.Context, repository BootstrapRepository, ids []string, role, domain string) (int, error) {
	if role != user.RoleAdmin && role != user.RoleOS || strings.TrimSpace(domain) == "" {
		return 0, ErrInvalidInput
	}
	if len(ids) == 0 {
		return 0, nil
	}
	return repository.SeedUsers(ctx, ids, role, strings.ToLower(domain))
}
