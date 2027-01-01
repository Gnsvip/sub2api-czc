package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	_ "golang.org/x/image/webp"
)

var (
	ErrPersonalMenuNotFound = infraerrors.NotFound("PERSONAL_MENU_NOT_FOUND", "personal menu item not found")
	ErrPersonalMenuInvalid  = infraerrors.BadRequest("PERSONAL_MENU_INVALID", "invalid personal menu item")
)

// The sidebar never receives the link, copy text, Markdown or embedded image.
type PersonalMenuEntry struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Icon     string `json:"icon"`
	Audience string `json:"audience"`
	Mode     string `json:"mode"`
}

type PersonalMenuSummary struct {
	PersonalMenuEntry
	SortOrder int  `json:"sort_order"`
	Enabled   bool `json:"enabled"`
}

type PersonalMenuContent struct {
	Content   string `json:"content"`
	URL       string `json:"url"`
	CopyText  string `json:"copy_text"`
	ImageData string `json:"image_data"`
}

type PersonalMenuItem struct {
	PersonalMenuSummary
	PersonalMenuContent
}

type PersonalMenuDetail struct {
	PersonalMenuEntry
	PersonalMenuContent
}

type PersonalMenuRepository interface {
	List(ctx context.Context) ([]PersonalMenuSummary, error)
	GetByID(ctx context.Context, id int64) (*PersonalMenuItem, error)
	Create(ctx context.Context, item *PersonalMenuItem) error
	Update(ctx context.Context, item *PersonalMenuItem) error
	SetEnabled(ctx context.Context, id int64, enabled bool) error
	Delete(ctx context.Context, id int64) error
}

type PersonalMenuService struct {
	repo  PersonalMenuRepository
	users UserRepository
}

func NewPersonalMenuService(repo PersonalMenuRepository, users UserRepository) *PersonalMenuService {
	return &PersonalMenuService{repo: repo, users: users}
}

func (s *PersonalMenuService) List(ctx context.Context) ([]PersonalMenuSummary, error) {
	return s.repo.List(ctx)
}

func (s *PersonalMenuService) GetByID(ctx context.Context, id int64) (*PersonalMenuItem, error) {
	return s.repo.GetByID(ctx, id)
}

func (s *PersonalMenuService) Create(ctx context.Context, item PersonalMenuItem) (*PersonalMenuItem, error) {
	item.ID = 0
	if !item.normalizeAndValidate() {
		return nil, ErrPersonalMenuInvalid
	}
	if err := s.repo.Create(ctx, &item); err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *PersonalMenuService) Update(ctx context.Context, id int64, item PersonalMenuItem) (*PersonalMenuItem, error) {
	item.ID = id
	if !item.normalizeAndValidate() {
		return nil, ErrPersonalMenuInvalid
	}
	if err := s.repo.Update(ctx, &item); err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *PersonalMenuService) SetEnabled(ctx context.Context, id int64, enabled bool) error {
	return s.repo.SetEnabled(ctx, id, enabled)
}

func (s *PersonalMenuService) Delete(ctx context.Context, id int64) error {
	return s.repo.Delete(ctx, id)
}

func (s *PersonalMenuService) viewer(ctx context.Context, userID int64) (*User, error) {
	user, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil || !user.IsActive() {
		return nil, ErrUserNotActive
	}
	return user, nil
}

func (m PersonalMenuSummary) visibleTo(user *User) bool {
	// Only legacy announcements may omit their audience.
	return m.Enabled && m.Audience != "" && domain.AnnouncementAudienceMatches(m.Audience, user.IsVIP)
}

func (s *PersonalMenuService) ListForUser(ctx context.Context, userID int64) ([]PersonalMenuEntry, error) {
	items, err := s.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	entries := make([]PersonalMenuEntry, 0, len(items))
	if len(items) == 0 {
		return entries, nil
	}
	user, err := s.viewer(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.visibleTo(user) {
			entries = append(entries, item.PersonalMenuEntry)
		}
	}
	return entries, nil
}

func (s *PersonalMenuService) GetForUser(ctx context.Context, userID, id int64) (*PersonalMenuDetail, error) {
	user, err := s.viewer(ctx, userID)
	if err != nil {
		return nil, err
	}
	item, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !item.visibleTo(user) {
		return nil, ErrPersonalMenuNotFound
	}
	return &PersonalMenuDetail{PersonalMenuEntry: item.PersonalMenuEntry, PersonalMenuContent: item.PersonalMenuContent}, nil
}

func (m *PersonalMenuItem) normalizeAndValidate() bool {
	m.Title = strings.TrimSpace(m.Title)
	m.URL = strings.TrimSpace(m.URL)
	m.CopyText = strings.TrimSpace(m.CopyText)
	if m.Title == "" || utf8.RuneCountInString(m.Title) > 40 || strings.IndexFunc(m.Title, unicode.IsControl) >= 0 ||
		m.SortOrder < 0 || m.SortOrder > 9999 || utf8.RuneCountInString(m.Content) > 30000 ||
		utf8.RuneCountInString(m.CopyText) > 256 || strings.ContainsRune(m.Content, '\x00') || strings.ContainsRune(m.CopyText, '\x00') {
		return false
	}
	switch m.Icon {
	case "users", "gift", "chat", "sparkles", "book", "link", "mail", "badge":
	default:
		return false
	}
	switch m.Audience {
	case domain.AnnouncementAudienceAll, domain.AnnouncementAudienceStandard, domain.AnnouncementAudienceSVIP:
	default:
		return false
	}
	switch m.Mode {
	case "link":
		return m.Content == "" && m.CopyText == "" && m.ImageData == "" && validPersonalMenuLink(m.URL)
	case "page", "popup":
		return m.URL == "" && (strings.TrimSpace(m.Content) != "" || m.CopyText != "" || m.ImageData != "") &&
			(m.ImageData == "" || validPersonalMenuImage(m.ImageData))
	default:
		return false
	}
}

func validPersonalMenuLink(value string) bool {
	if utf8.RuneCountInString(value) > 2048 || strings.Contains(value, "\\") || strings.IndexFunc(value, unicode.IsSpace) >= 0 {
		return false
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return false
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return false
		}
	}
	return true
}

func validPersonalMenuImage(data string) bool {
	const maxBytes = 1 << 20
	header, payload, ok := strings.Cut(data, ",")
	if !ok || len(payload) > base64.StdEncoding.EncodedLen(maxBytes) || strings.ContainsAny(payload, "\r\n") {
		return false
	}
	switch header {
	case "data:image/png;base64", "data:image/jpeg;base64", "data:image/webp;base64":
	default:
		return false
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(payload)
	if err != nil || len(raw) > maxBytes {
		return false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || header != "data:image/"+format+";base64" ||
		cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 4096 || cfg.Height > 4096 {
		return false
	}
	// Only decode after bounding dimensions. Reject truncated images even if the header is valid.
	_, _, err = image.Decode(bytes.NewReader(raw))
	return err == nil
}
