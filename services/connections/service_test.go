package connections_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/services/connections"
)

func mail() *murphy.Connection {
	return &murphy.Connection{
		Name: "Company mail", Type: murphy.ConnectionType_CONNECTION_TYPE_EMAIL, Secret: "env://SMTP_PASSWORD",
		Settings: &murphy.Connection_Email{Email: &murphy.EmailSettings{From: "Murphy <murphy@example.com>", Host: "smtp.example.com", Port: 587, Username: "murphy"}},
	}
}

func TestAConnectionReadsItsSecretFromAReferenceAndStartsPending(t *testing.T) {
	repo := NewMockRepository(t)
	var kept []string
	repo.EXPECT().CreateConnection(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, connection *murphy.Connection) error {
		kept = append(kept, connection.GetSecret())
		return nil
	})

	for _, secret := range []string{"env://SMTP_PASSWORD", "file:///run/secrets/smtp", "aws-ssm:///murphy/smtp-password"} {
		in := mail()
		in.Secret = secret
		created, err := connections.New(repo).CreateConnection(t.Context(), in)
		require.NoError(t, err)
		assert.Equal(t, murphy.ConnectionStatus_CONNECTION_STATUS_PENDING, created.GetStatus())
	}

	assert.Equal(t, []string{"env://SMTP_PASSWORD", "file:///run/secrets/smtp", "aws-ssm:///murphy/smtp-password"}, kept)
}

func TestAnEmailConnectionWithoutASecretNeedsNoUsername(t *testing.T) {
	repo := NewMockRepository(t)
	repo.EXPECT().CreateConnection(mock.Anything, mock.Anything).Return(nil)
	in := mail()
	in.Secret, in.GetEmail().Username = "", ""

	_, err := connections.New(repo).CreateConnection(t.Context(), in)

	require.NoError(t, err)
}

func TestAnInvalidConnectionIsRefusedAndNotKept(t *testing.T) {
	cases := map[string]func(*murphy.Connection){
		"a sender that isn't an email":  func(c *murphy.Connection) { c.GetEmail().From = "Murphy" },
		"the password itself":           func(c *murphy.Connection) { c.Secret = "hunter2" },
		"an unknown secret store":       func(c *murphy.Connection) { c.Secret = "vault://murphy/smtp" },
		"an env reference with a path":  func(c *murphy.Connection) { c.Secret = "env://SMTP/PASSWORD" },
		"a file reference without path": func(c *murphy.Connection) { c.Secret = "file://" },
		"a secret without a username":   func(c *murphy.Connection) { c.GetEmail().Username = "" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			repo := NewMockRepository(t)
			in := mail()
			change(in)

			_, err := connections.New(repo).CreateConnection(t.Context(), in)

			require.ErrorIs(t, err, murphy.ErrInvalid)
		})
	}
}
