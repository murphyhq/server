package main

import (
	"context"
	"net/http"
	"slices"

	"github.com/murphyhq/server/client"
)

func seedEmail(ctx context.Context, api *client.ClientWithResponses, server string) error {
	current, err := api.ListConnectionsWithResponse(ctx, nil)
	if err := expect(current, err, http.StatusOK, "list connections"); err != nil {
		return err
	}
	if slices.ContainsFunc(current.JSON200.Items, func(connection client.Connection) bool { return connection.Type == client.ConnectionTypeEmail }) {
		return nil
	}
	created, err := api.CreateConnectionWithResponse(ctx, nil, client.ConnectionInput{
		Name: "Mailpit", Type: client.ConnectionTypeEmail, Secret: new("env://MURPHY_SECRET_SMTP_PASSWORD"),
		Email: client.EmailSettings{From: "Murphy <murphy@murphy.test>", Host: server, Port: 1025, Username: new("murphy")},
	})
	return expect(created, err, http.StatusCreated, "connect to the mail server")
}
