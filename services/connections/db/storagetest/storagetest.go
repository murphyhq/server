package storagetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/services/connections"
)

const maxID = "ffffffff-ffff-ffff-ffff-ffffffffffff"

func Run(t *testing.T, open func(t *testing.T) connections.Repository) {
	t.Run("keeps a connection with its settings, one of each type, until deleted", func(t *testing.T) {
		repo := open(t)
		mail := email("Company mail", "smtp.example.com")
		require.NoError(t, repo.CreateConnection(t.Context(), mail))

		got, err := repo.GetConnection(t.Context(), mail.GetId())
		require.NoError(t, err)
		listed, err := repo.ListConnections(t.Context(), maxID, 10)
		require.NoError(t, err)
		second := repo.CreateConnection(t.Context(), email("Other mail", "mail.example.com"))
		require.NoError(t, repo.DeleteConnection(t.Context(), mail.GetId()))
		_, deleted := repo.GetConnection(t.Context(), mail.GetId())

		assert.True(t, proto.Equal(mail, got), "got %v", got)
		require.Len(t, listed, 1)
		assert.True(t, proto.Equal(mail, listed[0]), "got %v", listed[0])
		assert.ErrorIs(t, second, murphy.ErrConflict, "one connection of each type")
		assert.ErrorIs(t, deleted, murphy.ErrNotFound)
	})

	t.Run("records a check only for the settings it checked, and an update starts pending", func(t *testing.T) {
		repo := open(t)
		checked := email("Company mail", "smtp.example.com")
		checked.UpdatedAt = timestamppb.New(time.Now().Add(-time.Minute).UTC().Truncate(time.Microsecond))
		require.NoError(t, repo.CreateConnection(t.Context(), checked))
		checked.Status, checked.Problem, checked.CheckedAt = murphy.ConnectionStatus_CONNECTION_STATUS_FAILING, "start TLS: certificate signed by unknown authority", murphy.Now()
		require.NoError(t, repo.RecordCheck(t.Context(), checked))
		failing, err := repo.GetConnection(t.Context(), checked.GetId())
		require.NoError(t, err)
		updated := email("Company mail", "mail.example.com")
		updated.Id = checked.GetId()
		require.NoError(t, repo.UpdateConnection(t.Context(), updated))

		checked.Status, checked.Problem = murphy.ConnectionStatus_CONNECTION_STATUS_READY, ""
		require.NoError(t, repo.RecordCheck(t.Context(), checked))
		all, err := repo.AllConnections(t.Context())
		require.NoError(t, err)

		assert.Equal(t, murphy.ConnectionStatus_CONNECTION_STATUS_FAILING, failing.GetStatus())
		assert.Equal(t, "start TLS: certificate signed by unknown authority", failing.GetProblem())
		assert.NotNil(t, failing.GetCheckedAt())
		require.Len(t, all, 1)
		assert.Equal(t, "mail.example.com", all[0].GetEmail().GetHost())
		assert.Equal(t, murphy.ConnectionStatus_CONNECTION_STATUS_PENDING, all[0].GetStatus(), "a check of the old settings doesn't apply to the new ones")
		assert.Empty(t, all[0].GetProblem())
		assert.Nil(t, all[0].GetCheckedAt())
	})
}

func email(name, host string) *murphy.Connection {
	now := murphy.Now()
	return &murphy.Connection{
		Id: murphy.NewID(), Name: name, Type: murphy.ConnectionType_CONNECTION_TYPE_EMAIL,
		Settings: &murphy.Connection_Email{Email: &murphy.EmailSettings{From: "Murphy <murphy@example.com>", Host: host, Port: 587, Username: "murphy"}},
		Secret:   "env://MURPHY_SECRET_SMTP", Status: murphy.ConnectionStatus_CONNECTION_STATUS_PENDING, CreatedAt: now, UpdatedAt: now,
	}
}
