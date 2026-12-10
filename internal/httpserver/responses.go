package httpserver

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/logger"
	"github.com/murphyhq/server/internal/telemetry"
	"github.com/murphyhq/server/internal/tracer"
)

type problem struct {
	Title   string `json:"title"`
	Status  int    `json:"status"`
	Detail  string `json:"detail,omitempty"`
	TraceID string `json:"trace_id,omitempty"`
}

func WriteProblem(w http.ResponseWriter, r *http.Request, status int, detail string) {
	if status < http.StatusInternalServerError && detail != "" {
		telemetry.Collect(r.Context(), telemetry.WithField("refusal", detail))
	}
	write(w, r, status, detail)
}

func write(w http.ResponseWriter, r *http.Request, status int, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problem{
		Title:   http.StatusText(status),
		Status:  status,
		Detail:  detail,
		TraceID: tracer.TraceID(r.Context()),
	})
}

func BadRequest(w http.ResponseWriter, r *http.Request, err error) {
	telemetry.Collect(r.Context(), telemetry.WithField("refusal", "the request doesn't match the API"))
	write(w, r, http.StatusBadRequest, err.Error())
}

func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, murphy.ErrInvalid):
		WriteProblem(w, r, http.StatusBadRequest, strings.ReplaceAll(err.Error(), "\n", "; "))
	case errors.Is(err, murphy.ErrNotFound):
		var notFound *murphy.NotFoundError
		detail := ""
		if errors.As(err, &notFound) {
			detail = notFound.Error()
		}
		WriteProblem(w, r, http.StatusNotFound, detail)
	case errors.Is(err, murphy.ErrConflict):
		WriteProblem(w, r, http.StatusConflict, "conflicts with an existing resource")
	case errors.Is(err, murphy.ErrUnauthenticated):
		WriteProblem(w, r, http.StatusUnauthorized, "sign in first")
	case errors.Is(err, murphy.ErrTooManyAttempts):
		detail := "too many failed attempts; try again later"
		if err != murphy.ErrTooManyAttempts {
			detail = err.Error()
		}
		WriteProblem(w, r, http.StatusTooManyRequests, detail)
	case errors.Is(err, murphy.ErrForbidden):
		var forbidden *murphy.ForbiddenError
		detail := "you aren't allowed to do this"
		if errors.As(err, &forbidden) {
			detail = forbidden.Reason
		}
		WriteProblem(w, r, http.StatusForbidden, detail)
	default:
		logger.Error(r.Context(), "request failed", telemetry.WithError(err))
		WriteProblem(w, r, http.StatusInternalServerError, "")
	}
}

func RejectUnknownParameters(spec *openapi3.T) func(http.Handler) http.Handler {
	routes := map[string]map[string]bool{}
	for path, item := range spec.Paths.Map() {
		for method, operation := range item.Operations() {
			names := map[string]bool{}
			for _, parameter := range append(item.Parameters, operation.Parameters...) {
				if parameter.Value.In == "query" {
					names[parameter.Value.Name] = true
				}
			}
			routes[method+" "+path] = names
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			allowed := routes[r.Pattern]
			for name := range r.URL.Query() {
				if !allowed[name] {
					WriteProblem(w, r, http.StatusBadRequest, "unknown query parameter "+name)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func ValidateRequests(spec *openapi3.T) func(http.Handler) http.Handler {
	openapi3.DefineStringFormatValidator("uuid", openapi3.NewRegexpFormatValidator(openapi3.FormatOfStringForUUIDOfRFC9562))
	routes := map[string]*routers.Route{}
	for path, item := range spec.Paths.Map() {
		for method, operation := range item.Operations() {
			routes[method+" "+path] = &routers.Route{Spec: spec, Path: path, PathItem: item, Method: method, Operation: operation}
		}
	}
	options := &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc, MultiError: true}
	known := RejectUnknownParameters(spec)

	return func(next http.Handler) http.Handler {
		return known(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			route := routes[r.Pattern]
			if route == nil {
				next.ServeHTTP(w, r)
				return
			}
			params := map[string]string{}
			for _, parameter := range append(route.PathItem.Parameters, route.Operation.Parameters...) {
				if parameter.Value.In == "path" {
					params[parameter.Value.Name] = r.PathValue(parameter.Value.Name)
				}
			}
			input := &openapi3filter.RequestValidationInput{Request: r, PathParams: params, Route: route, Options: options}
			if err := openapi3filter.ValidateRequest(r.Context(), input); err != nil {
				WriteProblem(w, r, http.StatusBadRequest, refusal(err))
				return
			}
			next.ServeHTTP(w, r)
		}))
	}
}

func refusal(err error) string {
	var many openapi3.MultiError
	if errors.As(err, &many) && len(many) > 0 && !isRequestError(err) {
		reasons := make([]string, len(many))
		for i, one := range many {
			reasons[i] = refusal(one)
		}
		return strings.Join(reasons, "; ")
	}
	var request *openapi3filter.RequestError
	if !errors.As(err, &request) {
		return err.Error()
	}
	field := ""
	if request.Parameter != nil {
		field = request.Parameter.Name
	}
	reasons := schemaReasons(request.Err, field)
	if len(reasons) == 0 {
		return request.Error()
	}
	return strings.Join(reasons, "; ")
}

func isRequestError(err error) bool {
	_, ok := err.(*openapi3filter.RequestError)
	return ok
}

func schemaReasons(err error, field string) []string {
	if many, ok := err.(openapi3.MultiError); ok {
		var reasons []string
		for _, one := range many {
			reasons = append(reasons, schemaReasons(one, field)...)
		}
		return reasons
	}
	var schema *openapi3.SchemaError
	if !errors.As(err, &schema) {
		return nil
	}
	path := strings.Join(append(strings.Fields(field), schema.JSONPointer()...), ".")
	reason := schema.Reason
	switch {
	case schema.SchemaField == "format" && schema.Schema.Format == "uuid":
		reason = "must be a UUID"
	case schema.SchemaField == "pattern" && schema.Schema.Pattern == `\S`:
		reason = "must not be blank"
	}
	if path == "" {
		return []string{reason}
	}
	return []string{path + ": " + reason}
}
