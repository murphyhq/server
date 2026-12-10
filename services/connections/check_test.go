package connections_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/secrets"
	"github.com/murphyhq/server/services/connections"
)

type checkSetup struct {
	check     *connections.Check
	secrets   *MockSecrets
	connector *MockConnector
	recorded  *murphy.Connection
}

func newCheck(t *testing.T, found ...*murphy.Connection) *checkSetup {
	repo := NewMockRepository(t)
	c := &checkSetup{secrets: NewMockSecrets(t), connector: NewMockConnector(t)}
	c.check = connections.NewCheck(repo, c.secrets, map[murphy.ConnectionType]connections.Connector{murphy.ConnectionType_CONNECTION_TYPE_EMAIL: c.connector})
	repo.EXPECT().AllConnections(mock.Anything).Return(found, nil).Once()
	repo.EXPECT().RecordCheck(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, checked *murphy.Connection) error {
		c.recorded = checked
		return nil
	}).Maybe()
	return c
}

func TestAConnectionThatWorksIsReady(t *testing.T) {
	c := newCheck(t, mail())
	c.secrets.EXPECT().Read(mock.Anything, "env://SMTP_PASSWORD").Return("hunter2", nil).Once()
	c.connector.EXPECT().Use(mock.Anything, mock.Anything, "hunter2").Return(nil).Once()

	require.NoError(t, c.check.Run(t.Context()))

	assert.Equal(t, murphy.ConnectionStatus_CONNECTION_STATUS_READY, c.recorded.GetStatus())
	assert.Empty(t, c.recorded.GetProblem())
	assert.NotNil(t, c.recorded.GetCheckedAt())
}

func TestASecretThatCantBeReadFailsTheConnectionWithoutTryingIt(t *testing.T) {
	c := newCheck(t, mail())
	c.secrets.EXPECT().Read(mock.Anything, mock.Anything).Return("", errors.Join(secrets.ErrMissing, errors.New("SMTP_PASSWORD isn't set"))).Once()

	require.NoError(t, c.check.Run(t.Context()))

	assert.Equal(t, murphy.ConnectionStatus_CONNECTION_STATUS_FAILING, c.recorded.GetStatus())
	assert.Contains(t, c.recorded.GetProblem(), "couldn't read the secret")
	assert.Contains(t, c.recorded.GetProblem(), "SMTP_PASSWORD isn't set")
}

func TestAServerThatRefusesTheSignInFailsTheConnection(t *testing.T) {
	c := newCheck(t, mail())
	c.secrets.EXPECT().Read(mock.Anything, mock.Anything).Return("wrong", nil).Once()
	c.connector.EXPECT().Use(mock.Anything, mock.Anything, "wrong").Return(errors.New("sign in to the mail server: 535 authentication failed")).Once()

	require.NoError(t, c.check.Run(t.Context()))

	assert.Equal(t, murphy.ConnectionStatus_CONNECTION_STATUS_FAILING, c.recorded.GetStatus())
	assert.Equal(t, "sign in to the mail server: 535 authentication failed", c.recorded.GetProblem())
}

func TestWithoutAConnectionItsConnectorStops(t *testing.T) {
	c := newCheck(t)
	c.connector.EXPECT().Stop().Once()

	require.NoError(t, c.check.Run(t.Context()))

	assert.Nil(t, c.recorded)
}
