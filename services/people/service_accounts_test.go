package people_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/services/people"
)

const terraform = "0195f3a0-0000-7000-8000-0000000000f1"

func TestAnAPITokenIsShownOnceAndOnlyItsHashIsKept(t *testing.T) {
	repo := NewMockRepository(t)
	repo.EXPECT().GetServiceAccount(mock.Anything, terraform).Return(&murphy.ServiceAccount{Id: terraform, Name: "terraform"}, nil)
	var stored *murphy.ApiToken
	repo.EXPECT().CreateApiToken(mock.Anything, mock.Anything).Run(func(_ context.Context, token *murphy.ApiToken) { stored = token }).Return(nil)

	token, secret, err := people.New(repo).CreateApiToken(t.Context(), &murphy.ApiToken{ServiceAccountId: terraform, Name: "github actions"})

	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(secret, "mat_"), "the prefix tells a token from a session")
	assert.Equal(t, hashOf(secret), stored.GetTokenHash())
	assert.NotContains(t, string(stored.GetTokenHash()), secret)
	assert.Same(t, stored, token)
}

func TestATokenForAServiceAccountThatDoesntExistIsNotFound(t *testing.T) {
	repo := NewMockRepository(t)
	repo.EXPECT().GetServiceAccount(mock.Anything, terraform).Return(nil, &murphy.NotFoundError{Entity: "service account"})

	_, _, err := people.New(repo).CreateApiToken(t.Context(), &murphy.ApiToken{ServiceAccountId: terraform, Name: "github actions"})

	require.ErrorIs(t, err, murphy.ErrNotFound)
	repo.AssertNotCalled(t, "CreateApiToken", mock.Anything, mock.Anything)
}

func TestATokenThatWouldAlreadyHaveExpiredIsRefused(t *testing.T) {
	repo := NewMockRepository(t)

	_, _, err := people.New(repo).CreateApiToken(t.Context(), &murphy.ApiToken{
		ServiceAccountId: terraform, Name: "github actions", ExpiresAt: timestamppb.New(time.Now().Add(-time.Hour)),
	})

	require.ErrorIs(t, err, murphy.ErrInvalid)
	assert.Contains(t, err.Error(), "expires_at must be in the future")
}

func tokenAuth(t *testing.T, lastUsed *timestamppb.Timestamp) (*people.Auth, *MockAuthRepository) {
	t.Helper()
	repo := NewMockAuthRepository(t)
	repo.EXPECT().GetActiveApiToken(mock.Anything, hashOf("mat_secret"), mock.Anything).Return(&murphy.ApiToken{Id: murphy.NewID(), ServiceAccountId: terraform, LastUsedAt: lastUsed}, nil).Maybe()
	repo.EXPECT().GetActiveApiToken(mock.Anything, mock.Anything, mock.Anything).Return(nil, &murphy.NotFoundError{Entity: "API token"}).Maybe()
	return people.NewAuth(repo, nil, nil, settings()), repo
}

func TestAnAPITokenActsAsItsServiceAccountWithAnAdminsRights(t *testing.T) {
	auth, repo := tokenAuth(t, timestamppb.Now())

	caller, err := auth.Authenticate(t.Context(), "mat_secret")

	require.NoError(t, err)
	assert.Equal(t, murphy.ServiceAccountActor(terraform), caller.Actor)
	assert.Equal(t, murphy.UserRole_USER_ROLE_ADMIN, caller.Role)
	assert.Nil(t, caller.Session, "a token is not a session")
	repo.AssertNotCalled(t, "GetActiveSession", mock.Anything, mock.Anything, mock.Anything)
}

func TestAnUnknownRevokedOrExpiredAPITokenIsRefused(t *testing.T) {
	auth, _ := tokenAuth(t, nil)

	_, err := auth.Authenticate(t.Context(), "mat_revoked")

	require.ErrorIs(t, err, murphy.ErrUnauthenticated)
}

func TestATokenUsedAMomentAgoIsNotWrittenAgain(t *testing.T) {
	auth, repo := tokenAuth(t, timestamppb.New(time.Now().Add(-time.Minute)))

	_, err := auth.Authenticate(t.Context(), "mat_secret")

	require.NoError(t, err)
	repo.AssertNotCalled(t, "MarkApiTokenUsed", mock.Anything, mock.Anything, mock.Anything)
}

func TestWhenATokenWasLastUsedIsKeptToWithinFiveMinutes(t *testing.T) {
	auth, repo := tokenAuth(t, timestamppb.New(time.Now().Add(-10*time.Minute)))
	repo.EXPECT().MarkApiTokenUsed(mock.Anything, mock.Anything, mock.Anything).Return(nil).Once()

	_, err := auth.Authenticate(t.Context(), "mat_secret")

	require.NoError(t, err)
}
