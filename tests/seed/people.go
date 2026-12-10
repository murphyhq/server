package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/murphyhq/server/client"
	"github.com/murphyhq/server/tests/murphytest"
)

const seededPassword = "murphy password"

type seededUser struct {
	name, email, timeZone string
	teams                 map[string]client.TeamRole
}

var seededUsers = []seededUser{
	{"Ana Costa", "ana@murphy.test", "Europe/Malta", map[string]client.TeamRole{"platform": client.Manager, "payments": client.Observer}},
	{"Bo Lindqvist", "bo@murphy.test", "Europe/Stockholm", map[string]client.TeamRole{"platform": client.Responder}},
	{"Cy Okafor", "cy@murphy.test", "Africa/Lagos", map[string]client.TeamRole{"payments": client.Responder}},
	{"Dee Park", "dee@murphy.test", "America/New_York", map[string]client.TeamRole{"payments": client.Manager}},
	{"Eli Navarro", "eli@murphy.test", "Europe/Lisbon", map[string]client.TeamRole{"mobile": client.Manager}},
	{"Fay Wong", "fay@murphy.test", "Asia/Singapore", map[string]client.TeamRole{"mobile": client.Responder}},
	{"Gus Müller", "gus@murphy.test", "Europe/Berlin", map[string]client.TeamRole{"mobile": client.Responder}},
	{"Hana Sato", "hana@murphy.test", "Asia/Tokyo", map[string]client.TeamRole{"mobile": client.Responder}},
	{"Ivo Petrov", "ivo@murphy.test", "Europe/Sofia", map[string]client.TeamRole{"mobile": client.Responder}},
	{"Jade Okoro", "jade@murphy.test", "Africa/Lagos", map[string]client.TeamRole{"mobile": client.Responder, "web": client.Observer}},
	{"Kai Lindgren", "kai@murphy.test", "Europe/Stockholm", map[string]client.TeamRole{"mobile": client.Observer}},
	{"Lena Fischer", "lena@murphy.test", "Europe/Berlin", map[string]client.TeamRole{"web": client.Manager}},
	{"Marco Rossi", "marco@murphy.test", "Europe/Rome", map[string]client.TeamRole{"web": client.Responder}},
	{"Nia Brooks", "nia@murphy.test", "America/New_York", map[string]client.TeamRole{"web": client.Responder}},
	{"Omar Haddad", "omar@murphy.test", "Asia/Dubai", map[string]client.TeamRole{"web": client.Responder}},
	{"Priya Raman", "priya@murphy.test", "Asia/Kolkata", map[string]client.TeamRole{"web": client.Responder}},
	{"Quinn Avery", "quinn@murphy.test", "America/Los_Angeles", map[string]client.TeamRole{"web": client.Responder}},
	{"Rafa Souza", "rafa@murphy.test", "America/Sao_Paulo", map[string]client.TeamRole{"web": client.Responder}},
	{"Sara Kim", "sara@murphy.test", "Asia/Seoul", map[string]client.TeamRole{"data": client.Manager}},
	{"Tom Becker", "tom@murphy.test", "Europe/Berlin", map[string]client.TeamRole{"data": client.Responder}},
	{"Uma Patel", "uma@murphy.test", "Asia/Kolkata", map[string]client.TeamRole{"data": client.Responder}},
	{"Vic Moreau", "vic@murphy.test", "Europe/Paris", map[string]client.TeamRole{"data": client.Responder}},
	{"Wen Li", "wen@murphy.test", "Asia/Shanghai", map[string]client.TeamRole{"data": client.Responder}},
	{"Xavi Ortega", "xavi@murphy.test", "Europe/Madrid", map[string]client.TeamRole{"data": client.Observer, "payments": client.Observer}},
	{"Yara Haddad", "yara@murphy.test", "Asia/Beirut", map[string]client.TeamRole{"sre": client.Manager}},
	{"Zoe Clarke", "zoe@murphy.test", "Europe/London", map[string]client.TeamRole{"sre": client.Responder, "platform": client.Responder}},
	{"Abe Turner", "abe@murphy.test", "America/Chicago", map[string]client.TeamRole{"sre": client.Responder}},
	{"Bea Silva", "bea@murphy.test", "America/Sao_Paulo", map[string]client.TeamRole{"sre": client.Responder}},
	{"Cal Nguyen", "cal@murphy.test", "Asia/Ho_Chi_Minh", map[string]client.TeamRole{"sre": client.Responder}},
	{"Dina Levi", "dina@murphy.test", "Asia/Jerusalem", map[string]client.TeamRole{"sre": client.Responder}},
	{"Emil Novak", "emil@murphy.test", "Europe/Prague", map[string]client.TeamRole{"sre": client.Responder}},
	{"Finn Walsh", "finn@murphy.test", "Europe/Dublin", map[string]client.TeamRole{"sre": client.Responder, "platform": client.Observer}},
	{"Gia Russo", "gia@murphy.test", "Europe/Rome", map[string]client.TeamRole{"security": client.Manager}},
	{"Hugo Martin", "hugo@murphy.test", "Europe/Paris", map[string]client.TeamRole{"security": client.Responder}},
	{"Iris Bauer", "iris@murphy.test", "Europe/Vienna", map[string]client.TeamRole{"security": client.Responder}},
	{"Jon Mendes", "jon@murphy.test", "Europe/Lisbon", map[string]client.TeamRole{"security": client.Responder}},
	{"Kira Ivanova", "kira@murphy.test", "Europe/Warsaw", map[string]client.TeamRole{"security": client.Responder}},
	{"Leo Ward", "leo@murphy.test", "Australia/Sydney", map[string]client.TeamRole{"security": client.Observer, "sre": client.Observer}},
	{"Mia Costa", "mia@murphy.test", "Europe/Lisbon", map[string]client.TeamRole{"platform": client.Responder}},
	{"Noah Fox", "noah@murphy.test", "America/Toronto", map[string]client.TeamRole{"platform": client.Responder}},
	{"Olga Smirnova", "olga@murphy.test", "Europe/Helsinki", map[string]client.TeamRole{"platform": client.Responder}},
	{"Pete Holm", "pete@murphy.test", "Europe/Oslo", map[string]client.TeamRole{"platform": client.Responder}},
	{"Rosa Diaz", "rosa@murphy.test", "America/Mexico_City", map[string]client.TeamRole{"payments": client.Responder}},
	{"Sam Reid", "sam@murphy.test", "Europe/London", map[string]client.TeamRole{"payments": client.Responder}},
	{"Tara Singh", "tara@murphy.test", "Asia/Kolkata", map[string]client.TeamRole{"payments": client.Responder}},
	{"Ugo Bianchi", "ugo@murphy.test", "Europe/Rome", map[string]client.TeamRole{"payments": client.Responder}},
	{"Vera Kral", "vera@murphy.test", "Europe/Prague", map[string]client.TeamRole{"payments": client.Responder, "web": client.Responder}},
	{"Will Grant", "will@murphy.test", "America/Denver", map[string]client.TeamRole{"data": client.Responder}},
	{"Xena Park", "xena@murphy.test", "Asia/Seoul", map[string]client.TeamRole{"mobile": client.Responder}},
	{"Yuri Volkov", "yuri@murphy.test", "Europe/Riga", map[string]client.TeamRole{"sre": client.Responder}},
}

var failingWebhooks = map[string]string{"dina": "/refuses", "yara": "/refuses", "noah": "/unavailable"}

func seedPeople(ctx context.Context, api *client.ClientWithResponses) (teams, users map[string]string, err error) {
	teams, err = byName(func(cursor *string) ([]client.Team, string, error) {
		page, err := api.ListTeamsWithResponse(ctx, &client.ListTeamsParams{Cursor: cursor})
		if err := expect(page, err, http.StatusOK, "list teams"); err != nil {
			return nil, "", err
		}
		return page.JSON200.Items, page.JSON200.NextCursor, nil
	}, func(team client.Team) (string, string) { return team.Name, team.Id })
	if err != nil {
		return nil, nil, err
	}
	for _, name := range teamNames() {
		if _, ok := teams[name]; ok {
			continue
		}
		created, err := api.CreateTeamWithResponse(ctx, nil, client.TeamInput{Name: name})
		if err := expect(created, err, http.StatusCreated, "create team "+name); err != nil {
			return nil, nil, err
		}
		teams[name] = created.JSON201.Id
	}

	users, err = byName(func(cursor *string) ([]client.User, string, error) {
		page, err := api.ListUsersWithResponse(ctx, &client.ListUsersParams{Cursor: cursor})
		if err := expect(page, err, http.StatusOK, "list users"); err != nil {
			return nil, "", err
		}
		return page.JSON200.Items, page.JSON200.NextCursor, nil
	}, func(user client.User) (string, string) { return user.Email, user.Id })
	if err != nil {
		return nil, nil, err
	}
	for _, user := range seededUsers {
		input := client.UserInput{Name: user.name, Email: user.email, TimeZone: &user.timeZone}
		if id, ok := users[user.email]; ok {
			updated, err := api.UpdateUserWithResponse(ctx, id, input)
			if err := expect(updated, err, http.StatusOK, "update user "+user.email); err != nil {
				return nil, nil, err
			}
		} else {
			created, err := api.CreateUserWithResponse(ctx, nil, input)
			if err := expect(created, err, http.StatusCreated, "create user "+user.email); err != nil {
				return nil, nil, err
			}
			users[user.email] = created.JSON201.Id
		}
		for team, role := range user.teams {
			member, err := api.SetTeamMemberWithResponse(ctx, teams[team], users[user.email], client.TeamMemberInput{Role: role})
			if err := expect(member, err, http.StatusOK, fmt.Sprintf("add %s to %s", user.email, team)); err != nil {
				return nil, nil, err
			}
		}
	}
	return teams, users, nil
}

func teamNames() []string {
	var names []string
	for _, user := range seededUsers {
		for team := range user.teams {
			names = append(names, team)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func signInEveryone(ctx context.Context, api *client.ClientWithResponses, apiURL string, users map[string]string) (*client.ClientWithResponses, map[string]*client.ClientWithResponses, error) {
	admin, err := signInAs(ctx, api, apiURL, users[murphytest.Ana], murphytest.Ana)
	if err != nil {
		return nil, nil, err
	}
	own := map[string]*client.ClientWithResponses{murphytest.Ana: admin}
	for _, user := range seededUsers {
		if user.email == murphytest.Ana {
			continue
		}
		signedIn, err := signInAs(ctx, admin, apiURL, users[user.email], user.email)
		if err != nil {
			return nil, nil, err
		}
		own[user.email] = signedIn
	}
	return admin, own, nil
}

func seedWebhooks(ctx context.Context, own map[string]*client.ClientWithResponses, receiver string) error {
	for _, user := range seededUsers {
		methods, err := own[user.email].ListContactMethodsWithResponse(ctx)
		if err := expect(methods, err, http.StatusOK, "list contact methods of "+user.email); err != nil {
			return err
		}
		if slices.ContainsFunc(methods.JSON200.Items, func(method client.ContactMethod) bool { return method.Type == client.ContactMethodTypeWebhook }) {
			continue
		}
		local, _, _ := strings.Cut(user.email, "@")
		created, err := own[user.email].CreateContactMethodWithResponse(ctx, nil, client.ContactMethodInput{Type: client.ContactMethodTypeWebhook, Address: receiver + failingWebhooks[local] + "/" + local})
		if err := expect(created, err, http.StatusCreated, "create webhook for "+user.email); err != nil {
			return err
		}
	}
	return nil
}

type seededPreference struct {
	email    string
	kind     client.NotificationKind
	channels []client.ContactMethodType
}

var seededPreferences = []seededPreference{
	{"ana@murphy.test", client.IncidentUpdates, []client.ContactMethodType{client.ContactMethodTypePush, client.ContactMethodTypeEmail}},
	{"bo@murphy.test", client.Covers, []client.ContactMethodType{}},
	{"cy@murphy.test", client.IncidentUpdates, []client.ContactMethodType{client.ContactMethodTypePush, client.ContactMethodTypeWebhook}},
	{"dee@murphy.test", client.ShiftReminders, []client.ContactMethodType{client.ContactMethodTypePush}},
	{"yara@murphy.test", client.IncidentUpdates, []client.ContactMethodType{client.ContactMethodTypeEmail}},
	{"yara@murphy.test", client.ShiftReminders, []client.ContactMethodType{client.ContactMethodTypeEmail}},
	{"leo@murphy.test", client.IncidentUpdates, []client.ContactMethodType{}},
}

func seedPreferences(ctx context.Context, own map[string]*client.ClientWithResponses) error {
	for _, preference := range seededPreferences {
		set, err := own[preference.email].SetNotificationPreferenceWithResponse(ctx, preference.kind, client.NotificationPreferenceInput{Channels: preference.channels})
		if err := expect(set, err, http.StatusOK, "choose how "+preference.email+" gets "+string(preference.kind)); err != nil {
			return err
		}
	}
	return nil
}

func signInAs(ctx context.Context, api *client.ClientWithResponses, apiURL, id, email string) (*client.ClientWithResponses, error) {
	link, err := api.CreatePasswordLinkWithResponse(ctx, id)
	if err := expect(link, err, http.StatusCreated, "create a set-password link for "+email); err != nil {
		return nil, err
	}
	parsed, err := url.Parse(link.JSON201.Link)
	if err != nil {
		return nil, fmt.Errorf("read the set-password link for %s: %w", email, err)
	}
	anonymous, err := client.NewClientWithResponses(apiURL)
	if err != nil {
		return nil, err
	}
	password := seededPassword
	set, err := anonymous.SetPasswordWithResponse(ctx, client.PasswordInput{Code: parsed.Query().Get("code"), Password: password})
	if err := expect(set, err, http.StatusNoContent, "set the password of "+email); err != nil {
		return nil, err
	}
	session, err := anonymous.CreateSessionWithResponse(ctx, client.SessionInput{Email: &email, Password: &password})
	if err := expect(session, err, http.StatusCreated, "sign in as "+email); err != nil {
		return nil, err
	}
	return murphytest.Authenticated(apiURL, session.JSON201.Token)
}

var seededServiceAccounts = []struct {
	name, token string
}{
	{"terraform", "infrastructure repository"},
	{"github-actions", "deploy workflow"},
}

func seedServiceAccounts(ctx context.Context, api *client.ClientWithResponses) error {
	accounts, err := byName(func(cursor *string) ([]client.ServiceAccount, string, error) {
		page, err := api.ListServiceAccountsWithResponse(ctx, &client.ListServiceAccountsParams{Cursor: cursor})
		if err := expect(page, err, http.StatusOK, "list service accounts"); err != nil {
			return nil, "", err
		}
		return page.JSON200.Items, page.JSON200.NextCursor, nil
	}, func(account client.ServiceAccount) (string, string) { return account.Name, account.Id })
	if err != nil {
		return err
	}
	for _, account := range seededServiceAccounts {
		if _, ok := accounts[account.name]; ok {
			continue
		}
		created, err := api.CreateServiceAccountWithResponse(ctx, nil, client.ServiceAccountInput{Name: account.name})
		if err := expect(created, err, http.StatusCreated, "create service account "+account.name); err != nil {
			return err
		}
		token, err := api.CreateApiTokenWithResponse(ctx, created.JSON201.Id, nil, client.ApiTokenInput{Name: account.token})
		if err := expect(token, err, http.StatusCreated, "create a token for "+account.name); err != nil {
			return err
		}
	}
	return nil
}
