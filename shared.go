package murphy

import (
	"crypto/sha256"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"
)

var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid")
	ErrConflict = errors.New("conflict")

	ErrUnauthenticated = errors.New("unauthenticated")
	ErrForbidden       = errors.New("forbidden")
	ErrTooManyAttempts = errors.New("too many attempts")
)

type FieldError struct {
	Field  string
	Reason string
}

func (e *FieldError) Error() string {
	return e.Field + " " + e.Reason
}

func (e *FieldError) Is(target error) bool {
	return target == ErrInvalid
}

type ForbiddenError struct {
	Reason string
}

func (e *ForbiddenError) Error() string {
	return "forbidden: " + e.Reason
}

func (e *ForbiddenError) Is(target error) bool {
	return target == ErrForbidden
}

type NotFoundError struct {
	Entity string
}

func (e *NotFoundError) Error() string {
	return e.Entity + " not found"
}

func (e *NotFoundError) Is(target error) bool {
	return target == ErrNotFound
}

func NewID() string {
	return uuid.NewV7().String()
}

func DerivedID(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	var id uuid.UUID
	copy(id[:], sum[:16])
	id[6] = id[6]&0x0f | 0x80
	id[8] = id[8]&0x3f | 0x80
	return id.String()
}

func Now() *timestamppb.Timestamp {
	return timestamppb.New(time.Now().UTC().Truncate(time.Microsecond))
}

func LookupID(entity, id string) error {
	if _, err := uuid.Parse(id); err != nil {
		return &NotFoundError{Entity: entity}
	}
	return nil
}

func Or[T comparable](value, fallback T) T {
	var zero T
	if value == zero {
		return fallback
	}
	return value
}

func invalid(field, reason string) error {
	return &FieldError{Field: field, Reason: reason}
}

func requireName(field, value string) error {
	switch {
	case strings.TrimSpace(value) == "":
		return invalid(field, "is required")
	case len(value) > 255:
		return invalid(field, "must be at most 255 characters")
	}
	return nil
}

func requireID(field, value string) error {
	if _, err := uuid.Parse(value); err != nil {
		return invalid(field, "must be a UUID")
	}
	return nil
}

var secretVariable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validSecretReference(field, reference string) error {
	ref, err := url.Parse(reference)
	if err == nil {
		switch ref.Scheme {
		case "env":
			if secretVariable.MatchString(ref.Host) && ref.Path == "" {
				return nil
			}
		case "file", "aws-ssm":
			if ref.Host == "" && len(ref.Path) > 1 {
				return nil
			}
		}
	}
	return invalid(field, "must be a secret reference: env://NAME, file:///path or aws-ssm:///name")
}

func (r NotificationReason) Text() string {
	return enumText(r, "NOTIFICATION_REASON_")
}

func (u Urgency) Text() string {
	return enumText(u, "URGENCY_")
}

func UrgencyFromText(text string) Urgency {
	return enumFromText[Urgency](Urgency_value, "URGENCY_", text)
}

type protoEnum interface {
	~int32
	String() string
}

func enumText[E protoEnum](value E, prefix string) string {
	if value == 0 {
		return ""
	}
	return strings.ToLower(strings.TrimPrefix(value.String(), prefix))
}

func enumFromText[E ~int32](values map[string]int32, prefix, text string) E {
	if text == "" {
		return 0
	}
	value, ok := values[prefix+strings.ToUpper(text)]
	if !ok || value == 0 {
		return -1
	}
	return E(value)
}

func UserActor(id string) *Actor {
	return &Actor{Type: ActorType_ACTOR_TYPE_USER, Id: id}
}

func ServiceAccountActor(id string) *Actor {
	return &Actor{Type: ActorType_ACTOR_TYPE_SERVICE_ACCOUNT, Id: id}
}

func (t ActorType) Text() string {
	return enumText(t, "ACTOR_TYPE_")
}

func (a *Actor) IsUser() bool {
	return a.GetType() == ActorType_ACTOR_TYPE_USER
}
