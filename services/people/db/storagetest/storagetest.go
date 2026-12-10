package storagetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/services/people"
)

const maxID = "ffffffff-ffff-ffff-ffff-ffffffffffff"

type Storage interface {
	people.Repository
	people.AuthRepository
}

func Run(t *testing.T, open func(t *testing.T) Storage) {
	t.Run("searches people by name or email, ignoring case", func(t *testing.T) {
		repo := open(t)
		ana := newUser("ana@example.com")
		bo := newUser("bo@example.com")
		bo.Name = "Bo Lindqvist"
		require.NoError(t, repo.CreateUser(t.Context(), ana))
		require.NoError(t, repo.CreateUser(t.Context(), bo))

		byName, err := repo.ListUsers(t.Context(), "LINDQ", maxID, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{bo.GetId()}, userIDs(byName))

		byEmail, err := repo.ListUsers(t.Context(), "Example.COM", maxID, 10)
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{ana.GetId(), bo.GetId()}, userIDs(byEmail))
	})

	t.Run("treats emails that differ only in case as the same address", func(t *testing.T) {
		repo := open(t)
		require.NoError(t, repo.CreateUser(t.Context(), newUser("ana@example.com")))

		err := repo.CreateUser(t.Context(), newUser("ANA@example.com"))
		assert.ErrorIs(t, err, murphy.ErrConflict)
	})

	t.Run("stores and reads back a user", func(t *testing.T) {
		repo := open(t)
		user := newUser("ana@example.com")

		require.NoError(t, repo.CreateUser(t.Context(), user))
		got, err := repo.GetUser(t.Context(), user.GetId())

		require.NoError(t, err)
		assert.Equal(t, user.GetEmail(), got.GetEmail())
		assert.Equal(t, user.GetTimeZone(), got.GetTimeZone())
		assert.Equal(t, user.GetStatus(), got.GetStatus())
	})

	t.Run("stores a new user with an email contact method for their address", func(t *testing.T) {
		repo := open(t)
		ana, bo := newUser("ana@example.com"), newUser("bo@example.com")

		require.NoError(t, repo.CreateUser(t.Context(), ana))
		require.NoError(t, repo.CreateUserWithIdentity(t.Context(), bo, newIdentity(bo, "bo-at-the-provider")))
		methods, err := repo.ListContactMethodsOfUsers(t.Context(), []string{ana.GetId(), bo.GetId()})

		require.NoError(t, err)
		require.Len(t, methods, 2)
		assert.Equal(t, []string{"ana@example.com", "bo@example.com"}, []string{methods[0].GetAddress(), methods[1].GetAddress()})
		assert.Equal(t, murphy.ContactMethodType_CONTACT_METHOD_TYPE_EMAIL, methods[0].GetType())
	})

	t.Run("keeps only the latest steps for each urgency, and forgets a contact method's steps with it", func(t *testing.T) {
		repo := open(t)
		ana := newUser("ana@example.com")
		require.NoError(t, repo.CreateUser(t.Context(), ana))
		hook, phone := newContactMethod(ana, murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK), newContactMethod(ana, murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK)
		require.NoError(t, repo.CreateContactMethod(t.Context(), hook))
		require.NoError(t, repo.CreateContactMethod(t.Context(), phone))
		high := func(steps ...*murphy.NotificationStep) *murphy.NotificationRule {
			return &murphy.NotificationRule{UserId: ana.GetId(), Urgency: murphy.Urgency_URGENCY_HIGH, Steps: steps}
		}
		step := func(method *murphy.ContactMethod, delay time.Duration) *murphy.NotificationStep {
			return &murphy.NotificationStep{ContactMethodId: method.GetId(), Delay: durationpb.New(delay)}
		}
		low := &murphy.NotificationRule{UserId: ana.GetId(), Urgency: murphy.Urgency_URGENCY_LOW, Steps: []*murphy.NotificationStep{step(hook, 0)}}
		require.NoError(t, repo.ReplaceNotificationRule(t.Context(), high(step(hook, 0)), time.Now()))
		require.NoError(t, repo.ReplaceNotificationRule(t.Context(), low, time.Now()))

		require.NoError(t, repo.ReplaceNotificationRule(t.Context(), high(step(phone, 0), step(hook, 2*time.Minute)), time.Now()))
		replaced, err := repo.ListNotificationRules(t.Context(), ana.GetId())
		require.NoError(t, err)
		require.NoError(t, repo.DeleteContactMethod(t.Context(), ana.GetId(), phone.GetId()))
		require.NoError(t, repo.DeleteNotificationRule(t.Context(), ana.GetId(), murphy.Urgency_URGENCY_LOW))
		after, err := repo.ListNotificationRules(t.Context(), ana.GetId())
		require.NoError(t, err)

		require.Len(t, replaced, 2)
		assert.Equal(t, murphy.Urgency_URGENCY_HIGH, replaced[0].GetUrgency())
		assert.Equal(t, []string{phone.GetId(), hook.GetId()}, []string{replaced[0].GetSteps()[0].GetContactMethodId(), replaced[0].GetSteps()[1].GetContactMethodId()})
		assert.Equal(t, 2*time.Minute, replaced[0].GetSteps()[1].GetDelay().AsDuration())
		assert.Equal(t, murphy.Urgency_URGENCY_LOW, replaced[1].GetUrgency())
		require.Len(t, after, 1, "the low urgency is back to the default")
		require.Len(t, after[0].GetSteps(), 1, "the deleted phone's step is gone")
		assert.Equal(t, hook.GetId(), after[0].GetSteps()[0].GetContactMethodId())
	})

	t.Run("keeps one choice of channels per kind, which can be none, until it's reset", func(t *testing.T) {
		repo := open(t)
		ana, bo := newUser("ana@example.com"), newUser("bo@example.com")
		require.NoError(t, repo.CreateUser(t.Context(), ana))
		require.NoError(t, repo.CreateUser(t.Context(), bo))
		updates, covers := murphy.NotificationKind_NOTIFICATION_KIND_INCIDENT_UPDATES, murphy.NotificationKind_NOTIFICATION_KIND_COVERS
		choose := func(user *murphy.User, kind murphy.NotificationKind, channels ...murphy.ContactMethodType) {
			require.NoError(t, repo.SetNotificationPreference(t.Context(), &murphy.NotificationPreference{UserId: user.GetId(), Kind: kind, Channels: channels}, time.Now()))
		}
		choose(ana, updates, murphy.ContactMethodType_CONTACT_METHOD_TYPE_EMAIL)
		choose(ana, updates, murphy.ContactMethodType_CONTACT_METHOD_TYPE_PUSH, murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK)
		choose(ana, covers)
		choose(bo, updates, murphy.ContactMethodType_CONTACT_METHOD_TYPE_EMAIL)

		chosen, err := repo.ListNotificationPreferences(t.Context(), ana.GetId())
		require.NoError(t, err)
		everyone, err := repo.ListNotificationPreferencesOfUsers(t.Context(), []string{ana.GetId(), bo.GetId()}, updates)
		require.NoError(t, err)
		require.NoError(t, repo.DeleteNotificationPreference(t.Context(), ana.GetId(), covers))
		reset, err := repo.ListNotificationPreferences(t.Context(), ana.GetId())
		require.NoError(t, err)

		require.Len(t, chosen, 2)
		assert.Equal(t, covers, chosen[0].GetKind())
		assert.Empty(t, chosen[0].GetChannels(), "covers turned off")
		assert.Equal(t, []murphy.ContactMethodType{murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK, murphy.ContactMethodType_CONTACT_METHOD_TYPE_PUSH}, chosen[1].GetChannels(), "the latest choice replaced the first")
		assert.True(t, chosen[1].GetCustom())
		assert.Len(t, everyone, 2)
		require.Len(t, reset, 1)
		assert.Equal(t, updates, reset[0].GetKind())
	})

	t.Run("hands a sign-in out once", func(t *testing.T) {
		repo := open(t)
		now := time.Now().UTC()
		signIn := newSignIn("state", now.Add(time.Minute))
		signIn.ReturnTo = "http://localhost:8090/"
		signIn.CodeChallenge = "challenge"
		require.NoError(t, repo.StartSignIn(t.Context(), signIn, now))

		first, err := repo.TakeSignIn(t.Context(), []byte("state"), now)
		require.NoError(t, err)
		_, again := repo.TakeSignIn(t.Context(), []byte("state"), now)

		assert.Equal(t, "verifier", first.GetVerifier())
		assert.Equal(t, "http://localhost:8090/", first.GetReturnTo())
		assert.Equal(t, "challenge", first.GetCodeChallenge())
		assert.ErrorIs(t, again, murphy.ErrNotFound)
	})

	t.Run("never hands out an expired sign-in", func(t *testing.T) {
		repo := open(t)
		now := time.Now().UTC()
		require.NoError(t, repo.StartSignIn(t.Context(), newSignIn("state", now.Add(time.Minute)), now))

		_, err := repo.TakeSignIn(t.Context(), []byte("state"), now.Add(2*time.Minute))

		assert.ErrorIs(t, err, murphy.ErrNotFound)
	})

	t.Run("hands a one-time code out once, with its challenge", func(t *testing.T) {
		repo := open(t)
		user := newUser("ana@example.com")
		now := time.Now().UTC()
		require.NoError(t, repo.CreateUser(t.Context(), user))
		require.NoError(t, repo.CreateOneTimeCode(t.Context(), newOneTimeCode(user, "code", "challenge", now.Add(time.Minute))))

		first, err := repo.TakeOneTimeCode(t.Context(), []byte("code"), now)
		require.NoError(t, err)
		_, again := repo.TakeOneTimeCode(t.Context(), []byte("code"), now)

		assert.Equal(t, user.GetId(), first.GetUserId())
		assert.Equal(t, "challenge", first.GetCodeChallenge())
		assert.Equal(t, murphy.OneTimeCodePurpose_ONE_TIME_CODE_PURPOSE_APP_SIGN_IN, first.GetPurpose())
		assert.ErrorIs(t, again, murphy.ErrNotFound)
	})

	t.Run("never hands out an expired one-time code", func(t *testing.T) {
		repo := open(t)
		user := newUser("ana@example.com")
		now := time.Now().UTC()
		require.NoError(t, repo.CreateUser(t.Context(), user))
		require.NoError(t, repo.CreateOneTimeCode(t.Context(), newOneTimeCode(user, "code", "", now.Add(time.Minute))))

		_, err := repo.TakeOneTimeCode(t.Context(), []byte("code"), now.Add(2*time.Minute))

		assert.ErrorIs(t, err, murphy.ErrNotFound)
	})

	t.Run("finds a person by their identity at the provider", func(t *testing.T) {
		repo := open(t)
		user := newUser("ana@example.com")
		require.NoError(t, repo.CreateUserWithIdentity(t.Context(), user, newIdentity(user, "ana-at-the-provider")))

		got, err := repo.GetIdentity(t.Context(), "https://id.example.com", "ana-at-the-provider")

		require.NoError(t, err)
		assert.Equal(t, user.GetId(), got.GetUserId())
	})

	t.Run("creates a user only together with their identity", func(t *testing.T) {
		repo := open(t)
		ana, bo := newUser("ana@example.com"), newUser("bo@example.com")
		require.NoError(t, repo.CreateUserWithIdentity(t.Context(), ana, newIdentity(ana, "taken")))

		err := repo.CreateUserWithIdentity(t.Context(), bo, newIdentity(bo, "taken"))
		_, lookup := repo.GetUserByEmail(t.Context(), "bo@example.com")

		assert.ErrorIs(t, err, murphy.ErrConflict)
		assert.ErrorIs(t, lookup, murphy.ErrNotFound, "the user is not created without the identity")
	})

	t.Run("a session works until it is revoked", func(t *testing.T) {
		repo := open(t)
		user := newUser("ana@example.com")
		now := time.Now().UTC()
		require.NoError(t, repo.CreateUser(t.Context(), user))
		require.NoError(t, repo.CreateSession(t.Context(), newSession(user, "token", now.Add(time.Hour))))

		active, role, err := repo.GetActiveSession(t.Context(), []byte("token"), now)
		require.NoError(t, err)
		require.NoError(t, repo.RevokeSession(t.Context(), []byte("token"), now))
		_, _, revoked := repo.GetActiveSession(t.Context(), []byte("token"), now)

		assert.Equal(t, user.GetId(), active.GetUserId())
		assert.Equal(t, murphy.UserRole_USER_ROLE_MEMBER, role, "the session says what the user may do")
		assert.ErrorIs(t, revoked, murphy.ErrNotFound)
	})

	t.Run("a session stops working when it expires", func(t *testing.T) {
		repo := open(t)
		user := newUser("ana@example.com")
		now := time.Now().UTC()
		require.NoError(t, repo.CreateUser(t.Context(), user))
		require.NoError(t, repo.CreateSession(t.Context(), newSession(user, "token", now.Add(time.Hour))))

		_, _, err := repo.GetActiveSession(t.Context(), []byte("token"), now.Add(2*time.Hour))

		assert.ErrorIs(t, err, murphy.ErrNotFound)
	})

	t.Run("a renewed session works until its new expiry", func(t *testing.T) {
		repo := open(t)
		user := newUser("ana@example.com")
		now := time.Now().UTC()
		require.NoError(t, repo.CreateUser(t.Context(), user))
		session := newSession(user, "token", now.Add(time.Hour))
		require.NoError(t, repo.CreateSession(t.Context(), session))

		require.NoError(t, repo.RenewSession(t.Context(), session.GetId(), now.Add(3*time.Hour), now))
		renewed, _, err := repo.GetActiveSession(t.Context(), []byte("token"), now.Add(2*time.Hour))

		require.NoError(t, err)
		assert.WithinDuration(t, now.Add(3*time.Hour), renewed.GetExpiresAt().AsTime(), time.Millisecond)
		assert.WithinDuration(t, session.GetRenewableUntil().AsTime(), renewed.GetRenewableUntil().AsTime(), time.Millisecond)
	})

	t.Run("renewing a revoked session doesn't bring it back", func(t *testing.T) {
		repo := open(t)
		user := newUser("ana@example.com")
		now := time.Now().UTC()
		require.NoError(t, repo.CreateUser(t.Context(), user))
		session := newSession(user, "token", now.Add(time.Hour))
		require.NoError(t, repo.CreateSession(t.Context(), session))
		require.NoError(t, repo.RevokeSession(t.Context(), []byte("token"), now))

		require.NoError(t, repo.RenewSession(t.Context(), session.GetId(), now.Add(3*time.Hour), now))
		_, _, err := repo.GetActiveSession(t.Context(), []byte("token"), now)

		assert.ErrorIs(t, err, murphy.ErrNotFound)
	})

	t.Run("a session stops working when its user is deactivated", func(t *testing.T) {
		repo := open(t)
		user := newUser("ana@example.com")
		now := time.Now().UTC()
		require.NoError(t, repo.CreateUser(t.Context(), user))
		require.NoError(t, repo.CreateSession(t.Context(), newSession(user, "token", now.Add(time.Hour))))
		user.Status = murphy.UserStatus_USER_STATUS_DEACTIVATED
		require.NoError(t, repo.UpdateUser(t.Context(), user))

		_, _, err := repo.GetActiveSession(t.Context(), []byte("token"), now)

		assert.ErrorIs(t, err, murphy.ErrNotFound)
	})

	t.Run("lists only a user's active sessions, newest first", func(t *testing.T) {
		repo := open(t)
		ana, bo := newUser("ana@example.com"), newUser("bo@example.com")
		now := time.Now().UTC()
		require.NoError(t, repo.CreateUser(t.Context(), ana))
		require.NoError(t, repo.CreateUser(t.Context(), bo))
		older, newer := newSession(ana, "older", now.Add(time.Hour)), newSession(ana, "newer", now.Add(time.Hour))
		require.NoError(t, repo.CreateSession(t.Context(), older))
		require.NoError(t, repo.CreateSession(t.Context(), newer))
		require.NoError(t, repo.CreateSession(t.Context(), newSession(ana, "expired", now.Add(-time.Minute))))
		require.NoError(t, repo.CreateSession(t.Context(), newSession(bo, "bos", now.Add(time.Hour))))

		got, err := repo.ListActiveSessions(t.Context(), ana.GetId(), maxID, 10, now)

		require.NoError(t, err)
		require.Len(t, got, 2)
		assert.Equal(t, []string{newer.GetId(), older.GetId()}, []string{got[0].GetId(), got[1].GetId()})
		assert.Equal(t, murphy.SessionClient_SESSION_CLIENT_TOKEN, got[0].GetClient())
	})

	t.Run("a session is ended only by its own user", func(t *testing.T) {
		repo := open(t)
		ana, bo := newUser("ana@example.com"), newUser("bo@example.com")
		now := time.Now().UTC()
		require.NoError(t, repo.CreateUser(t.Context(), ana))
		require.NoError(t, repo.CreateUser(t.Context(), bo))
		anas := newSession(ana, "anas", now.Add(time.Hour))
		require.NoError(t, repo.CreateSession(t.Context(), anas))

		byBo := repo.RevokeSessionOfUser(t.Context(), bo.GetId(), anas.GetId(), now)
		_, _, stillActive := repo.GetActiveSession(t.Context(), []byte("anas"), now)
		byAna := repo.RevokeSessionOfUser(t.Context(), ana.GetId(), anas.GetId(), now)
		_, _, ended := repo.GetActiveSession(t.Context(), []byte("anas"), now)

		assert.ErrorIs(t, byBo, murphy.ErrNotFound)
		assert.NoError(t, stillActive)
		assert.NoError(t, byAna)
		assert.ErrorIs(t, ended, murphy.ErrNotFound)
	})

	t.Run("ending all of a user's sessions also discards their unused codes", func(t *testing.T) {
		repo := open(t)
		ana, bo := newUser("ana@example.com"), newUser("bo@example.com")
		now := time.Now().UTC()
		require.NoError(t, repo.CreateUser(t.Context(), ana))
		require.NoError(t, repo.CreateUser(t.Context(), bo))
		require.NoError(t, repo.CreateSession(t.Context(), newSession(ana, "phone", now.Add(time.Hour))))
		require.NoError(t, repo.CreateSession(t.Context(), newSession(ana, "laptop", now.Add(time.Hour))))
		require.NoError(t, repo.CreateSession(t.Context(), newSession(bo, "bos", now.Add(time.Hour))))
		require.NoError(t, repo.CreateOneTimeCode(t.Context(), newOneTimeCode(ana, "connect", "", now.Add(time.Minute))))

		require.NoError(t, repo.EndSessionsOfUser(t.Context(), ana.GetId(), now))
		anas, err := repo.ListActiveSessions(t.Context(), ana.GetId(), maxID, 10, now)
		require.NoError(t, err)
		_, code := repo.TakeOneTimeCode(t.Context(), []byte("connect"), now)
		_, _, bos := repo.GetActiveSession(t.Context(), []byte("bos"), now)

		assert.Empty(t, anas)
		assert.ErrorIs(t, code, murphy.ErrNotFound)
		assert.NoError(t, bos, "other people's sessions are untouched")
	})

	t.Run("the first admin is claimed once", func(t *testing.T) {
		repo := open(t)
		ana, bo := newUser("ana@example.com"), newUser("bo@example.com")
		require.NoError(t, repo.CreateUser(t.Context(), ana))
		require.NoError(t, repo.CreateUser(t.Context(), bo))

		first, err := repo.ClaimFirstAdmin(t.Context(), ana.GetId(), time.Now().UTC())
		require.NoError(t, err)
		second, err := repo.ClaimFirstAdmin(t.Context(), bo.GetId(), time.Now().UTC())
		require.NoError(t, err)
		admin, err := repo.GetUser(t.Context(), ana.GetId())
		require.NoError(t, err)

		assert.True(t, first)
		assert.False(t, second)
		assert.Equal(t, murphy.UserRole_USER_ROLE_ADMIN, admin.GetRole())
	})

	t.Run("refuses a second user with the same email", func(t *testing.T) {
		repo := open(t)
		require.NoError(t, repo.CreateUser(t.Context(), newUser("ana@example.com")))

		assert.ErrorIs(t, repo.CreateUser(t.Context(), newUser("ana@example.com")), murphy.ErrConflict)
	})

	t.Run("refuses a second team with the same name", func(t *testing.T) {
		repo := open(t)
		require.NoError(t, repo.CreateTeam(t.Context(), newTeam("platform")))

		assert.ErrorIs(t, repo.CreateTeam(t.Context(), newTeam("platform")), murphy.ErrConflict)
	})

	t.Run("refuses a second service account with the same name", func(t *testing.T) {
		repo := open(t)
		require.NoError(t, repo.CreateServiceAccount(t.Context(), newServiceAccount("terraform")))

		assert.ErrorIs(t, repo.CreateServiceAccount(t.Context(), newServiceAccount("terraform")), murphy.ErrConflict)
	})

	t.Run("an API token works until it expires, and says when it was last used", func(t *testing.T) {
		repo := open(t)
		account := newServiceAccount("terraform")
		now := time.Now().UTC()
		lasting, expired := newApiToken(account, "lasting", nil), newApiToken(account, "expired", timestamppb.New(now.Add(-time.Minute)))
		require.NoError(t, repo.CreateServiceAccount(t.Context(), account))
		require.NoError(t, repo.CreateApiToken(t.Context(), lasting))
		require.NoError(t, repo.CreateApiToken(t.Context(), expired))

		active, err := repo.GetActiveApiToken(t.Context(), []byte("lasting"), now)
		require.NoError(t, err)
		_, past := repo.GetActiveApiToken(t.Context(), []byte("expired"), now)
		require.NoError(t, repo.MarkApiTokenUsed(t.Context(), lasting.GetId(), now))
		listed, err := repo.ListApiTokens(t.Context(), account.GetId(), maxID, 10)
		require.NoError(t, err)

		assert.Equal(t, account.GetId(), active.GetServiceAccountId())
		assert.ErrorIs(t, past, murphy.ErrNotFound)
		assert.Equal(t, []string{expired.GetId(), lasting.GetId()}, tokenIDs(listed), "newest first")
		assert.WithinDuration(t, now, listed[1].GetLastUsedAt().AsTime(), time.Millisecond)
	})

	t.Run("an API token is revoked only through its own service account, and goes with it", func(t *testing.T) {
		repo := open(t)
		terraform, ci := newServiceAccount("terraform"), newServiceAccount("ci")
		first, second := newApiToken(terraform, "first", nil), newApiToken(terraform, "second", nil)
		require.NoError(t, repo.CreateServiceAccount(t.Context(), terraform))
		require.NoError(t, repo.CreateServiceAccount(t.Context(), ci))
		require.NoError(t, repo.CreateApiToken(t.Context(), first))
		require.NoError(t, repo.CreateApiToken(t.Context(), second))

		otherAccount := repo.DeleteApiToken(t.Context(), ci.GetId(), first.GetId())
		require.NoError(t, repo.DeleteApiToken(t.Context(), terraform.GetId(), first.GetId()))
		_, revoked := repo.GetActiveApiToken(t.Context(), []byte("first"), time.Now())
		require.NoError(t, repo.DeleteServiceAccount(t.Context(), terraform.GetId()))
		_, deleted := repo.GetActiveApiToken(t.Context(), []byte("second"), time.Now())

		assert.ErrorIs(t, otherAccount, murphy.ErrNotFound)
		assert.ErrorIs(t, revoked, murphy.ErrNotFound)
		assert.ErrorIs(t, deleted, murphy.ErrNotFound)
	})

	t.Run("lists service accounts newest first, and names many in one call", func(t *testing.T) {
		repo := open(t)
		terraform, ci := newServiceAccount("terraform"), newServiceAccount("ci")
		require.NoError(t, repo.CreateServiceAccount(t.Context(), terraform))
		require.NoError(t, repo.CreateServiceAccount(t.Context(), ci))
		ci.Name, ci.UpdatedAt = "github actions", murphy.Now()
		require.NoError(t, repo.UpdateServiceAccount(t.Context(), ci))

		all, err := repo.ListServiceAccounts(t.Context(), maxID, 10)
		require.NoError(t, err)
		names, err := repo.ServiceAccountNames(t.Context(), []string{terraform.GetId(), ci.GetId(), murphy.NewID()})
		require.NoError(t, err)

		assert.Equal(t, []string{ci.GetId(), terraform.GetId()}, []string{all[0].GetId(), all[1].GetId()})
		assert.Equal(t, map[string]string{terraform.GetId(): "terraform", ci.GetId(): "github actions"}, names)
	})

	t.Run("lists teams newest first from a cursor", func(t *testing.T) {
		repo := open(t)
		first, second := newTeam("platform"), newTeam("payments")
		require.NoError(t, repo.CreateTeam(t.Context(), first))
		require.NoError(t, repo.CreateTeam(t.Context(), second))

		all, err := repo.ListTeams(t.Context(), maxID, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{second.GetId(), first.GetId()}, teamIDs(all))

		page, err := repo.ListTeams(t.Context(), second.GetId(), 10)
		require.NoError(t, err)
		assert.Equal(t, []string{first.GetId()}, teamIDs(page))
	})

	t.Run("setting a membership again changes the role", func(t *testing.T) {
		repo := open(t)
		team, user := newTeam("platform"), newUser("ana@example.com")
		require.NoError(t, repo.CreateTeam(t.Context(), team))
		require.NoError(t, repo.CreateUser(t.Context(), user))

		require.NoError(t, repo.SetMembership(t.Context(), newMembership(team, user, murphy.TeamRole_TEAM_ROLE_RESPONDER)))
		require.NoError(t, repo.SetMembership(t.Context(), newMembership(team, user, murphy.TeamRole_TEAM_ROLE_MANAGER)))

		members, err := repo.ListMemberships(t.Context(), team.GetId())
		require.NoError(t, err)
		require.Len(t, members, 1)
		assert.Equal(t, murphy.TeamRole_TEAM_ROLE_MANAGER, members[0].GetRole())
	})

	t.Run("deleting a team or a user removes their memberships", func(t *testing.T) {
		repo := open(t)
		platform, payments := newTeam("platform"), newTeam("payments")
		ana, bo := newUser("ana@example.com"), newUser("bo@example.com")
		for _, team := range []*murphy.Team{platform, payments} {
			require.NoError(t, repo.CreateTeam(t.Context(), team))
		}
		for _, user := range []*murphy.User{ana, bo} {
			require.NoError(t, repo.CreateUser(t.Context(), user))
			require.NoError(t, repo.SetMembership(t.Context(), newMembership(platform, user, murphy.TeamRole_TEAM_ROLE_RESPONDER)))
		}
		require.NoError(t, repo.SetMembership(t.Context(), newMembership(payments, ana, murphy.TeamRole_TEAM_ROLE_OBSERVER)))

		require.NoError(t, repo.DeleteUser(t.Context(), bo.GetId()))
		require.NoError(t, repo.DeleteTeam(t.Context(), payments.GetId()))

		members, err := repo.ListMemberships(t.Context(), platform.GetId())
		require.NoError(t, err)
		require.Len(t, members, 1)
		assert.Equal(t, ana.GetId(), members[0].GetUserId())
		_, err = repo.GetMembership(t.Context(), payments.GetId(), ana.GetId())
		assert.ErrorIs(t, err, murphy.ErrNotFound)
	})

	t.Run("names many users and teams in one call", func(t *testing.T) {
		repo := open(t)
		ana, bo := newUser("ana@example.com"), newUser("bo@example.com")
		team := newTeam("platform")
		require.NoError(t, repo.CreateUser(t.Context(), ana))
		require.NoError(t, repo.CreateUser(t.Context(), bo))
		require.NoError(t, repo.CreateTeam(t.Context(), team))

		users, err := repo.UserNames(t.Context(), []string{ana.GetId(), murphy.NewID(), bo.GetId()})
		require.NoError(t, err)
		assert.Equal(t, map[string]string{ana.GetId(): ana.GetName(), bo.GetId(): bo.GetName()}, users)

		teams, err := repo.TeamNames(t.Context(), []string{murphy.NewID(), team.GetId()})
		require.NoError(t, err)
		assert.Equal(t, map[string]string{team.GetId(): team.GetName()}, teams)
	})

	t.Run("finds which of many users are active in one call", func(t *testing.T) {
		repo := open(t)
		ana, bo := newUser("ana@example.com"), newUser("bo@example.com")
		bo.Status = murphy.UserStatus_USER_STATUS_DEACTIVATED
		require.NoError(t, repo.CreateUser(t.Context(), ana))
		require.NoError(t, repo.CreateUser(t.Context(), bo))

		active, err := repo.ActiveUsers(t.Context(), []string{ana.GetId(), bo.GetId(), murphy.NewID()})

		require.NoError(t, err)
		assert.Equal(t, []string{ana.GetId()}, active)
	})

	t.Run("lists the contact methods of many users in one call", func(t *testing.T) {
		repo := open(t)
		ana, bo, cy := newUser("ana@example.com"), newUser("bo@example.com"), newUser("cy@example.com")
		for _, user := range []*murphy.User{ana, bo, cy} {
			require.NoError(t, repo.CreateUser(t.Context(), user))
		}
		anaHook, boHook, cyHook := newContactMethod(ana, murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK), newContactMethod(bo, murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK), newContactMethod(cy, murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK)
		for _, method := range []*murphy.ContactMethod{anaHook, boHook, cyHook} {
			require.NoError(t, repo.CreateContactMethod(t.Context(), method))
		}

		methods, err := repo.ListContactMethodsOfUsers(t.Context(), []string{ana.GetId(), bo.GetId(), murphy.NewID()})

		require.NoError(t, err)
		addresses := make([]string, len(methods))
		for i, method := range methods {
			addresses[i] = method.GetAddress()
		}
		assert.ElementsMatch(t, []string{"ana@example.com", anaHook.GetAddress(), "bo@example.com", boHook.GetAddress()}, addresses)
	})

	t.Run("keeps a disabled contact method with why, but never hands it out for paging", func(t *testing.T) {
		repo := open(t)
		ana := newUser("ana@example.com")
		require.NoError(t, repo.CreateUser(t.Context(), ana))
		dead, working := newContactMethod(ana, murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK), newContactMethod(ana, murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK)
		require.NoError(t, repo.CreateContactMethod(t.Context(), dead))
		require.NoError(t, repo.CreateContactMethod(t.Context(), working))
		at := time.Now().UTC().Truncate(time.Millisecond)

		require.NoError(t, repo.DisableContactMethod(t.Context(), &murphy.ContactMethod{Id: dead.GetId(), Address: dead.GetAddress(), DisabledAt: timestamppb.New(at), DisabledReason: "gone"}))

		got, err := repo.GetContactMethod(t.Context(), ana.GetId(), dead.GetId())
		require.NoError(t, err)
		assert.WithinDuration(t, at, got.GetDisabledAt().AsTime(), time.Millisecond)
		assert.Equal(t, "gone", got.GetDisabledReason())
		listed, err := repo.ListContactMethods(t.Context(), ana.GetId())
		require.NoError(t, err)
		assert.Len(t, listed, 3, "the person still sees it, next to their email and the working one")
		paging, err := repo.ListContactMethodsOfUsers(t.Context(), []string{ana.GetId()})
		require.NoError(t, err)
		addresses := make([]string, len(paging))
		for i, method := range paging {
			addresses[i] = method.GetAddress()
		}
		assert.ElementsMatch(t, []string{"ana@example.com", working.GetAddress()}, addresses)
	})

	t.Run("someone else's contact method is never found, changed or deleted", func(t *testing.T) {
		repo := open(t)
		ana, bo := newUser("ana@example.com"), newUser("bo@example.com")
		require.NoError(t, repo.CreateUser(t.Context(), ana))
		require.NoError(t, repo.CreateUser(t.Context(), bo))
		method := newContactMethod(ana, murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK)
		require.NoError(t, repo.CreateContactMethod(t.Context(), method))
		changed := &murphy.ContactMethod{Id: method.GetId(), UserId: bo.GetId(), Type: method.GetType(), Address: "https://example.com/bo", UpdatedAt: murphy.Now()}

		_, read := repo.GetContactMethod(t.Context(), bo.GetId(), method.GetId())
		update := repo.UpdateContactMethod(t.Context(), changed)
		deleted := repo.DeleteContactMethod(t.Context(), bo.GetId(), method.GetId())

		assert.ErrorIs(t, read, murphy.ErrNotFound)
		assert.ErrorIs(t, update, murphy.ErrNotFound)
		assert.ErrorIs(t, deleted, murphy.ErrNotFound)
		kept, err := repo.GetContactMethod(t.Context(), ana.GetId(), method.GetId())
		require.NoError(t, err)
		assert.Equal(t, method.GetAddress(), kept.GetAddress())
	})

	t.Run("disabling leaves a contact method alone once its address has changed", func(t *testing.T) {
		repo := open(t)
		ana := newUser("ana@example.com")
		require.NoError(t, repo.CreateUser(t.Context(), ana))
		method := newContactMethod(ana, murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK)
		require.NoError(t, repo.CreateContactMethod(t.Context(), method))
		dead := method.GetAddress()
		method.Address, method.UpdatedAt = "https://example.com/new", murphy.Now()
		require.NoError(t, repo.UpdateContactMethod(t.Context(), method))

		require.NoError(t, repo.DisableContactMethod(t.Context(), &murphy.ContactMethod{Id: method.GetId(), Address: dead, DisabledAt: murphy.Now(), DisabledReason: "gone"}))

		got, err := repo.GetContactMethod(t.Context(), ana.GetId(), method.GetId())
		require.NoError(t, err)
		assert.Nil(t, got.GetDisabledAt())
	})

	t.Run("an update enables a disabled contact method again", func(t *testing.T) {
		repo := open(t)
		ana := newUser("ana@example.com")
		require.NoError(t, repo.CreateUser(t.Context(), ana))
		method := newContactMethod(ana, murphy.ContactMethodType_CONTACT_METHOD_TYPE_WEBHOOK)
		require.NoError(t, repo.CreateContactMethod(t.Context(), method))
		require.NoError(t, repo.DisableContactMethod(t.Context(), &murphy.ContactMethod{Id: method.GetId(), Address: method.GetAddress(), DisabledAt: murphy.Now(), DisabledReason: "gone"}))

		method.Address, method.UpdatedAt = "https://example.com/new", murphy.Now()
		require.NoError(t, repo.UpdateContactMethod(t.Context(), method))

		got, err := repo.GetContactMethod(t.Context(), ana.GetId(), method.GetId())
		require.NoError(t, err)
		assert.Nil(t, got.GetDisabledAt())
		assert.Empty(t, got.GetDisabledReason())
	})

	t.Run("keeps one password hash per person, replaced when set again", func(t *testing.T) {
		repo := open(t)
		ana := newUser("ana@example.com")
		require.NoError(t, repo.CreateUser(t.Context(), ana))
		_, missing := repo.GetPasswordHash(t.Context(), ana.GetId())

		require.NoError(t, repo.SetPassword(t.Context(), ana.GetId(), "$argon2id$first", time.Now()))
		require.NoError(t, repo.SetPassword(t.Context(), ana.GetId(), "$argon2id$second", time.Now()))

		got, err := repo.GetPasswordHash(t.Context(), ana.GetId())
		require.NoError(t, err)
		assert.ErrorIs(t, missing, murphy.ErrNotFound)
		assert.Equal(t, "$argon2id$second", got)
	})

	t.Run("reports missing users, teams and memberships", func(t *testing.T) {
		repo := open(t)
		_, err := repo.GetUser(t.Context(), murphy.NewID())
		assert.ErrorIs(t, err, murphy.ErrNotFound)
		_, err = repo.GetTeam(t.Context(), murphy.NewID())
		assert.ErrorIs(t, err, murphy.ErrNotFound)
		assert.ErrorIs(t, repo.UpdateTeam(t.Context(), newTeam("ghost")), murphy.ErrNotFound)
		assert.ErrorIs(t, repo.DeleteTeam(t.Context(), murphy.NewID()), murphy.ErrNotFound)
		assert.ErrorIs(t, repo.DeleteMembership(t.Context(), murphy.NewID(), murphy.NewID()), murphy.ErrNotFound)
	})
}

func newUser(email string) *murphy.User {
	now := murphy.Now()
	return &murphy.User{
		Id: murphy.NewID(), Name: email, Email: email, TimeZone: "Europe/Malta",
		Status: murphy.UserStatus_USER_STATUS_ACTIVE, Role: murphy.UserRole_USER_ROLE_MEMBER, CreatedAt: now, UpdatedAt: now,
	}
}

func newSignIn(state string, expiresAt time.Time) *murphy.SignIn {
	now := murphy.Now()
	return &murphy.SignIn{
		Id: murphy.NewID(), StateHash: []byte(state), Nonce: "nonce", Verifier: "verifier",
		ExpiresAt: timestamppb.New(expiresAt), CreatedAt: now, UpdatedAt: now,
	}
}

func newIdentity(user *murphy.User, subject string) *murphy.Identity {
	now := murphy.Now()
	return &murphy.Identity{Id: murphy.NewID(), UserId: user.GetId(), Issuer: "https://id.example.com", Subject: subject, CreatedAt: now, UpdatedAt: now}
}

func newSession(user *murphy.User, token string, expiresAt time.Time) *murphy.Session {
	now := murphy.Now()
	return &murphy.Session{
		Id: murphy.NewID(), UserId: user.GetId(), TokenHash: []byte(token), Client: murphy.SessionClient_SESSION_CLIENT_TOKEN,
		ExpiresAt: timestamppb.New(expiresAt), RenewableUntil: timestamppb.New(expiresAt.Add(24 * time.Hour)), CreatedAt: now, UpdatedAt: now,
	}
}

func newContactMethod(user *murphy.User, kind murphy.ContactMethodType) *murphy.ContactMethod {
	now := murphy.Now()
	return &murphy.ContactMethod{Id: murphy.NewID(), UserId: user.GetId(), Type: kind, Address: "https://example.com/" + murphy.NewID(), CreatedAt: now, UpdatedAt: now}
}

func newServiceAccount(name string) *murphy.ServiceAccount {
	now := murphy.Now()
	return &murphy.ServiceAccount{Id: murphy.NewID(), Name: name, CreatedAt: now, UpdatedAt: now}
}

func newApiToken(account *murphy.ServiceAccount, token string, expiresAt *timestamppb.Timestamp) *murphy.ApiToken {
	now := murphy.Now()
	return &murphy.ApiToken{
		Id: murphy.NewID(), ServiceAccountId: account.GetId(), Name: token, TokenHash: []byte(token), ExpiresAt: expiresAt, CreatedAt: now, UpdatedAt: now,
	}
}

func tokenIDs(tokens []*murphy.ApiToken) []string {
	ids := make([]string, len(tokens))
	for i, token := range tokens {
		ids[i] = token.GetId()
	}
	return ids
}

func newTeam(name string) *murphy.Team {
	now := murphy.Now()
	return &murphy.Team{Id: murphy.NewID(), Name: name, CreatedAt: now, UpdatedAt: now}
}

func newMembership(team *murphy.Team, user *murphy.User, role murphy.TeamRole) *murphy.TeamMembership {
	now := murphy.Now()
	return &murphy.TeamMembership{Id: murphy.NewID(), TeamId: team.GetId(), UserId: user.GetId(), Role: role, CreatedAt: now, UpdatedAt: now}
}

func teamIDs(teams []*murphy.Team) []string {
	ids := make([]string, len(teams))
	for i, team := range teams {
		ids[i] = team.GetId()
	}
	return ids
}

func newOneTimeCode(user *murphy.User, code, challenge string, expiresAt time.Time) *murphy.OneTimeCode {
	now := murphy.Now()
	return &murphy.OneTimeCode{
		Id: murphy.NewID(), CodeHash: []byte(code), UserId: user.GetId(), Purpose: murphy.OneTimeCodePurpose_ONE_TIME_CODE_PURPOSE_APP_SIGN_IN,
		CodeChallenge: challenge, ExpiresAt: timestamppb.New(expiresAt), CreatedAt: now, UpdatedAt: now,
	}
}

func userIDs(users []*murphy.User) []string {
	ids := make([]string, len(users))
	for i, user := range users {
		ids[i] = user.GetId()
	}
	return ids
}
