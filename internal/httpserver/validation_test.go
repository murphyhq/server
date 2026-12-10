package httpserver_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/murphyhq/server/internal/httpserver"
)

const thingsSpec = `
openapi: 3.0.3
info: {title: things, version: "1"}
paths:
  /things/{id}:
    parameters:
      - {name: id, in: path, required: true, schema: {type: string, format: uuid}}
    put:
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required: [name, owner]
              properties:
                name: {type: string, minLength: 1, maxLength: 255, pattern: '\S'}
                owner:
                  type: object
                  required: [id]
                  properties:
                    id: {type: string, format: uuid}
      responses:
        "204": {description: done}
`

func TestARequestThatBreaksTheSpecIsRefusedWithEveryReason(t *testing.T) {
	spec, err := openapi3.NewLoader().LoadFromData([]byte(thingsSpec))
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.Handle("PUT /things/{id}", httpserver.ValidateRequests(spec)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
	request := httptest.NewRequest(http.MethodPut, "/things/nope", strings.NewReader(`{"name": "  ", "owner": {"id": "nope"}}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()

	mux.ServeHTTP(recorder, request)

	var problem struct{ Detail string }
	require.NoError(t, json.NewDecoder(recorder.Body).Decode(&problem))
	assert.Equal(t, http.StatusBadRequest, recorder.Code)
	assert.Contains(t, problem.Detail, "id: must be a UUID")
	assert.Contains(t, problem.Detail, "name: must not be blank")
	assert.Contains(t, problem.Detail, "owner.id: must be a UUID")
}
