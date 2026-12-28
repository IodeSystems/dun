package acpgw

// The host's typed API: gat (github.com/iodesystems/gwag/v2/gw/gat) at
// the host-scoped route /api/ (docs/dun-acp.md "The typed API";
// docs/notes/api-stack.md increment b). Each op is a huma operation that
// gat.Register also captures, so GraphQL dispatches to it in process.
// Served: POST and GET /api/graphql (a document, or a JSON array of
// documents: gat's batch) and GET /api/schema/{graphql,openapi}. The ops'
// own REST paths are on apiHandler's mux too, but serveAPI passes it only
// paths under /api/, so no REST op is reachable.
//
// Every op registers here, in newAPI, before gat.RegisterHuma builds the
// schema: StrictRegister(true) makes a later Register panic, naming the
// op. The schema is committed (api.graphql; api_test.go compares it).

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/iodesystems/gwag/v2/gw/gat"
)

// apiServedInSetup is the huma operation metadata key an op sets to true
// when setup mode serves it (setup.go); setupPolicy answers every other
// op with 503 there. hostRoute.setupOK is the same rule for a route.
const apiServedInSetup = "dun.servedInSetup"

// newAPI builds the gateway's gat API: its ops, the setup policy, and
// gat's routes under /api.
func (s *Server) newAPI() http.Handler {
	mux := http.NewServeMux()
	conf := huma.DefaultConfig("dun", "1")                         // the GraphQL namespace: dun { v1 { … } }
	conf.DocsPath, conf.OpenAPIPath, conf.SchemasPath = "", "", "" // gat serves the schema views under /api/schema/
	// No $schema links: no REST op is served, and the link transformer
	// cannot add its field to a body with a field named Schema (ModelAnswer).
	conf.CreateHooks = nil
	api := humago.New(mux, conf)
	api.UseMiddleware(s.setupPolicy(api))
	g, err := gat.New()
	if err != nil {
		panic("acpgw: gat.New: " + err.Error()) // gat.New with no registrations does not fail
	}
	g.StrictRegister(true)
	// Only dun.v1.op: a desk names the version it was built against, so a
	// later version (RegisterHumaVersion) does not change what it reads.
	g.VersionedOnly(true)

	gat.Register(api, g, huma.Operation{
		OperationID: "model",
		Method:      http.MethodGet,
		Path:        "/model",
		Summary:     "The host's model: a snapshot, or the deltas after since in epoch (GET /model's answer).",
	}, s.apiModel)
	s.registerSubs(api, g) // apisubs.go: modelDeltas, trustEvents
	s.registerOps(api, g)  // apiops.go: the mutations, and the reads the model will not hold

	if err := gat.RegisterHuma(api, g, "/api"); err != nil {
		panic("acpgw: gat.RegisterHuma: " + err.Error()) // the ops above are this package's: a test builds them
	}
	return mux
}

// serveAPI serves /api/ (a setupRoute: setupPolicy decides per op).
func (s *Server) serveAPI(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	s.api.ServeHTTP(w, r)
}

// setupPolicy answers an op with 503 in setup mode unless its metadata
// says setup mode serves it. A huma middleware: gat runs it on its
// in-process calls, so a GraphQL field gets the error with
// extensions.status 503.
func (s *Server) setupPolicy(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		if served, _ := ctx.Operation().Metadata[apiServedInSetup].(bool); !served {
			if err := s.setupErr(); err != nil {
				_ = huma.WriteErr(api, ctx, http.StatusServiceUnavailable, err.Error())
				return
			}
		}
		next(ctx)
	}
}

// opErr is why a function behind an op and its old route or method has
// no answer: the HTTP status the route answers with, and its words. The
// op answers the same status (a GraphQL error's extensions.status).
type opErr struct {
	code int
	msg  string
}

func (e *opErr) Error() string { return e.msg }

// write answers an old route with e.
func (e *opErr) write(w http.ResponseWriter) { http.Error(w, e.msg, e.code) }

// op is e as an op's error: nil when e is.
func (e *opErr) op() error {
	if e == nil {
		return nil
	}
	return huma.NewError(e.code, e.msg)
}

type modelIn struct {
	Since uint64 `query:"since" doc:"The seq the desk has; 0 (or none) for a snapshot."`
	Epoch string `query:"epoch" doc:"The epoch the desk's seq is in; another one gets a snapshot."`
}

type modelOut struct {
	Body ModelAnswer
}

// apiModel is the query model(since, epoch): what GET /model answers,
// from the same read (modelRead).
func (s *Server) apiModel(ctx context.Context, in *modelIn) (*modelOut, error) {
	a, err := s.modelRead(ctx, in.Since, in.Epoch)
	if err != nil {
		return nil, err.op()
	}
	return &modelOut{Body: a}, nil
}
