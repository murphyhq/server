package notifications

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
)

const EmailActionLifetime = 24 * time.Hour

var (
	errBrokenLink  = &murphy.FieldError{Field: "link", Reason: "this link isn't one Murphy made, or it was cut short; open it from the email again"}
	errExpiredLink = &murphy.FieldError{Field: "link", Reason: "this link has expired; links in page emails work for 24 hours"}
)

type EmailLinks struct {
	key     ed25519.PrivateKey
	baseURL string
}

func NewEmailLinks(key ed25519.PrivateKey, publicURL string) *EmailLinks {
	return &EmailLinks{key: key, baseURL: strings.TrimSuffix(publicURL, "/")}
}

func (l *EmailLinks) For(notification *murphy.Notification, kind murphy.EmailActionKind, now time.Time) string {
	payload, _ := proto.Marshal(&murphy.EmailAction{
		NotificationId: notification.GetId(),
		UserId:         notification.GetUserId(),
		IncidentId:     notification.GetIncident().GetId(),
		Kind:           kind,
		ExpiresAt:      timestamppb.New(now.Add(EmailActionLifetime)),
	})
	encode := base64.RawURLEncoding.EncodeToString
	return l.baseURL + "/v1/email-actions/" + encode(payload) + "." + encode(ed25519.Sign(l.key, payload))
}

func ReadEmailAction(token string, keys []ed25519.PublicKey, now time.Time) (*murphy.EmailAction, error) {
	encoded, encodedSignature, _ := strings.Cut(token, ".")
	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, errBrokenLink
	}
	signature, err := base64.RawURLEncoding.DecodeString(encodedSignature)
	if err != nil || !signedByAny(keys, payload, signature) {
		return nil, errBrokenLink
	}
	action := &murphy.EmailAction{}
	if err := proto.Unmarshal(payload, action); err != nil {
		return nil, errBrokenLink
	}
	if !now.Before(action.GetExpiresAt().AsTime()) {
		return nil, errExpiredLink
	}
	return action, nil
}

func signedByAny(keys []ed25519.PublicKey, payload, signature []byte) bool {
	for _, key := range keys {
		if ed25519.Verify(key, payload, signature) {
			return true
		}
	}
	return false
}
