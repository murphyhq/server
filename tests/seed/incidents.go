package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/murphyhq/server/client"
)

type seededAlert struct {
	service, dedupKey, summary string
	resolved                   bool
}

var seededAlerts = []seededAlert{
	{"storefront", "checkout-5xx", "Checkout is returning 5xx for 12% of requests", false},
	{"kubernetes", "node-pressure", "3 nodes in eu-west-1b under memory pressure", false},
	{"postgres-cluster", "replica-lag", "Replica lag above 30s on pg-main-2", true},
	{"auth-gateway", "login-latency", "SSO logins taking over 8s at p95", false},
	{"fraud-checks", "scoring-timeout", "Fraud scoring timing out for 4% of payments", false},
	{"ios-app", "push-failures", "Push delivery failures above 5% on iOS", false},
	{"warehouse-etl", "nightly-load", "Nightly load into the warehouse failed", false},
	{"dns", "resolver-errors", "SERVFAIL rate rising on internal resolvers", false},
	{"cdn", "image-origin", "Image origin returning 503", true},
}

var seededNotes = []string{
	"Rolled back the 14:02 deploy of the payments client; error rate is dropping.",
	"Root cause: the new client retried declined cards. A fix is in review.",
}

func seedIncidents(ctx context.Context, api *client.ClientWithResponses, ingest string, keys, roles map[string]string) error {
	var fired []seededAlert
	for _, alert := range seededAlerts {
		key, ok := keys[alert.service]
		if !ok {
			continue
		}
		if err := sendAlert(ctx, ingest, key, alert, "firing"); err != nil {
			return err
		}
		fired = append(fired, alert)
	}
	if len(fired) == 0 {
		return nil
	}
	if err := seedOpenedByHand(ctx, api, roles["Incident commander"]); err != nil {
		return err
	}
	time.Sleep(3 * time.Second)
	for _, alert := range fired {
		if !alert.resolved {
			continue
		}
		if err := sendAlert(ctx, ingest, keys[alert.service], alert, "resolved"); err != nil {
			return err
		}
	}
	return nil
}

func sendAlert(ctx context.Context, ingest, key string, alert seededAlert, status string) error {
	body, err := json.Marshal(map[string]string{"dedup_key": alert.dedupKey, "status": status, "summary": alert.summary})
	if err != nil {
		return fmt.Errorf("encode alert %s: %w", alert.dedupKey, err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, ingest+"/v1/alerts", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build alert %s: %w", alert.dedupKey, err)
	}
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("send alert %s: %w", alert.dedupKey, err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		return fmt.Errorf("send alert %s: %s", alert.dedupKey, response.Status)
	}
	return nil
}

func seedOpenedByHand(ctx context.Context, api *client.ClientWithResponses, commander string) error {
	services, err := serviceIDs(ctx, api)
	if err != nil {
		return err
	}
	opened, err := api.OpenIncidentWithResponse(ctx, nil, client.IncidentInput{Service: client.Reference{Id: services["checkout-api"]}, Title: "Card payments declined more often than usual"})
	if err := expect(opened, err, http.StatusCreated, "open an incident by hand"); err != nil {
		return err
	}
	for _, text := range seededNotes {
		note, err := api.AddIncidentNoteWithResponse(ctx, opened.JSON201.Id, nil, client.NoteInput{Text: text})
		if err := expect(note, err, http.StatusCreated, "add a note"); err != nil {
			return err
		}
	}
	session, err := api.GetSessionWithResponse(ctx)
	if err := expect(session, err, http.StatusOK, "read who signed in"); err != nil {
		return err
	}
	role, err := api.SetIncidentRoleWithResponse(ctx, opened.JSON201.Id, commander, client.IncidentRoleHolderInput{User: client.Reference{Id: session.JSON200.User.Id}})
	return expect(role, err, http.StatusNoContent, "make someone incident commander")
}

var seededIncidentRoles = []client.IncidentRoleInput{
	{Name: "Incident commander", Description: new("Leads the response: decides what happens next and who does it.")},
	{Name: "Communications lead", Description: new("Keeps stakeholders and customers updated.")},
	{Name: "Scribe", Description: new("Writes down what happens, for the review afterwards.")},
}

func seedIncidentRoles(ctx context.Context, api *client.ClientWithResponses) (map[string]string, error) {
	roles, err := byName(func(cursor *string) ([]client.IncidentRole, string, error) {
		page, err := api.ListIncidentRolesWithResponse(ctx, &client.ListIncidentRolesParams{Cursor: cursor})
		if err := expect(page, err, http.StatusOK, "list incident roles"); err != nil {
			return nil, "", err
		}
		return page.JSON200.Items, page.JSON200.NextCursor, nil
	}, func(role client.IncidentRole) (string, string) { return role.Name, role.Id })
	if err != nil {
		return nil, err
	}
	for _, role := range seededIncidentRoles {
		if _, ok := roles[role.Name]; ok {
			continue
		}
		created, err := api.CreateIncidentRoleWithResponse(ctx, nil, role)
		if err := expect(created, err, http.StatusCreated, "create incident role "+role.Name); err != nil {
			return nil, err
		}
		roles[role.Name] = created.JSON201.Id
	}
	return roles, nil
}
