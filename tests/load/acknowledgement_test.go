//go:build load

package load

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	vegeta "github.com/tsenart/vegeta/v12/lib"

	"github.com/murphyhq/server/tests/murphytest"
)

const updateDelayP99 = 5 * time.Second

func TestEveryAcknowledgementReachesEveryonePagedAndStopsTheirWaitingSteps(t *testing.T) {
	p := profile(t)
	m := murphytest.New(t)
	m.EmailThroughMailpit()
	waiting := p.Duration + 30*time.Second
	responders := []*murphytest.User{
		m.User(murphytest.WithPhone(), murphytest.EmailAfter(waiting)),
		m.User(murphytest.WithPhone(), murphytest.EmailAfter(waiting)),
		m.User(murphytest.WithPhone(), murphytest.EmailAfter(waiting)),
	}
	service := m.Service(murphytest.Pages(responders[0].Target(), responders[1].Target(), responders[2].Target()))
	run := uuid.NewV4().String()[:8]

	var hits atomic.Uint64
	alerts := func(target *vegeta.Target) error {
		payload := murphytest.Generic(fmt.Sprintf("%s-%d", run, hits.Add(1)), "firing")
		target.Method = http.MethodPost
		target.URL = ingestURL + payload.Path
		target.Body = payload.Body
		target.Header = http.Header{"Content-Type": {payload.ContentType}, "Authorization": {"Bearer " + service.Key()}}
		return nil
	}
	attack(t, p, "acknowledgement intake", alerts, Thresholds{Success: 1, P99: 500 * time.Millisecond}, nil)
	watch := newPageWatch(m.API, service.ID)
	watch.awaitAll(t, p.Settle)
	ids := watch.listIncidents(t)
	require.NotEmpty(t, ids, "incidents were opened and paged")

	acks := newAcknowledgements(m, ids)
	attack(t, p, "acknowledgements", acks.next, Thresholds{Success: 1, P99: 500 * time.Millisecond}, acks.observe)
	acks.rest(t)

	delays := acks.updatesOn(responders, p.Settle)
	p50, p90, p99 := percentile(delays, 0.5), percentile(delays, 0.9), percentile(delays, 0.99)
	t.Logf("time from acknowledging to the update reaching each phone, over %d updates: p50 %s, p90 %s, p99 %s", len(delays), p50, p90, p99)
	assert.Len(t, delays, len(ids)*len(responders), "everyone paged hears of every acknowledgement once")
	assert.LessOrEqual(t, p99, updateDelayP99, "p99 time from acknowledging to the update on the phone")
	nobodyIsEmailed(responders, 45*time.Second)
}

type acknowledgements struct {
	m    *murphytest.Murphy
	ids  []string
	hits atomic.Uint64
	mu   sync.Mutex
	done map[string]time.Time
}

func newAcknowledgements(m *murphytest.Murphy, ids []string) *acknowledgements {
	return &acknowledgements{m: m, ids: ids, done: map[string]time.Time{}}
}

func (a *acknowledgements) next(target *vegeta.Target) error {
	id := a.ids[(a.hits.Add(1)-1)%uint64(len(a.ids))]
	target.Method = http.MethodPost
	target.URL = a.m.APIURL() + "/v1/incidents/" + id + "/acknowledge"
	target.Header = http.Header{"Authorization": {"Bearer " + a.m.Session()}}
	return nil
}

func (a *acknowledgements) observe(result *vegeta.Result) {
	id := strings.TrimSuffix(strings.TrimPrefix(result.URL, a.m.APIURL()+"/v1/incidents/"), "/acknowledge")
	if result.Code != http.StatusOK {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, acknowledged := a.done[id]; !acknowledged {
		a.done[id] = result.Timestamp.Add(result.Latency)
	}
}

func (a *acknowledgements) rest(t *testing.T) {
	t.Helper()
	for _, id := range a.ids {
		if _, acknowledged := a.done[id]; acknowledged {
			continue
		}
		got, err := a.m.API.AcknowledgeIncidentWithResponse(t.Context(), id, nil)
		require.NoError(t, err, "acknowledge incident %s", id)
		require.Equal(t, http.StatusOK, got.StatusCode(), "acknowledge incident %s", id)
		a.done[id] = time.Now()
	}
}

func (a *acknowledgements) at(id string) time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.done[id]
}

func (a *acknowledgements) updatesOn(responders []*murphytest.User, within time.Duration) []time.Duration {
	var delays []time.Duration
	for _, responder := range responders {
		for _, push := range responder.Phone().AwaitPushes(2*len(a.ids), within) {
			if push.Category == "update" {
				delays = append(delays, push.At.Sub(a.at(push.Subject.ID)))
			}
		}
	}
	slices.Sort(delays)
	return delays
}

func nobodyIsEmailed(responders []*murphytest.User, wait time.Duration) {
	for _, responder := range responders {
		responder.Mailbox().GetsNoMoreFor(0, wait)
	}
}
