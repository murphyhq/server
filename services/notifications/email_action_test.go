package notifications_test

import (
	"crypto/ed25519"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/services/notifications"
)

func TestAnEmailLinkActsOnlyAsSignedAndUntilItExpires(t *testing.T) {
	public, private, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	other, _, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	now := time.Now()
	page := &murphy.Notification{Id: murphy.NewID(), UserId: murphy.NewID(), Incident: &murphy.Incident{Id: murphy.NewID()}}
	link := notifications.NewEmailLinks(private, "https://murphy.example.com/").For(page, murphy.EmailActionKind_EMAIL_ACTION_KIND_RESOLVE, now)
	token := strings.TrimPrefix(link, "https://murphy.example.com/v1/email-actions/")

	read, err := notifications.ReadEmailAction(token, []ed25519.PublicKey{other, public}, now.Add(time.Hour))
	require.NoError(t, err)
	_, expired := notifications.ReadEmailAction(token, []ed25519.PublicKey{public}, now.Add(notifications.EmailActionLifetime))
	_, foreign := notifications.ReadEmailAction(token, []ed25519.PublicKey{other}, now)
	_, cut := notifications.ReadEmailAction(token[:len(token)-4], []ed25519.PublicKey{public}, now)

	assert.Equal(t, page.GetIncident().GetId(), read.GetIncidentId())
	assert.Equal(t, page.GetUserId(), read.GetUserId())
	assert.Equal(t, murphy.EmailActionKind_EMAIL_ACTION_KIND_RESOLVE, read.GetKind())
	assert.ErrorContains(t, expired, "expired")
	assert.ErrorContains(t, foreign, "isn't one Murphy made", "signed by a key the install doesn't serve")
	assert.ErrorContains(t, cut, "isn't one Murphy made")
}
