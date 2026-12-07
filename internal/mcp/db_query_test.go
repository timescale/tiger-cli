package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/timescale/tiger-cli/internal/api"
	"github.com/timescale/tiger-cli/internal/api/mocks"
	"github.com/timescale/tiger-cli/internal/common"
	"github.com/timescale/tiger-cli/internal/config"
)

// withExecuteQuery stubs common.ExecuteQuery — otherwise the point where the
// tool would open a real database connection — asserting the target and
// arguments the handler passed down and returning result and err in their
// place. Expectation
// and return value are configured together, the way an API client mock's are,
// so nothing about a case leaks into the next one.
func withExecuteQuery(wantTarget *common.ConnectionTarget, want common.ExecuteQueryArgs, result *common.QueryResult, err error) runOption {
	return withSetup(func(t *testing.T) {
		original := common.ExecuteQuery
		common.ExecuteQuery = func(_ context.Context, _ *config.Config, gotTarget *common.ConnectionTarget, got common.ExecuteQueryArgs) (*common.QueryResult, error) {
			t.Helper()
			if diff := cmp.Diff(wantTarget, gotTarget); diff != "" {
				t.Errorf("ExecuteQuery target mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("ExecuteQuery args mismatch (-want +got):\n%s", diff)
			}
			return result, err
		}
		t.Cleanup(func() { common.ExecuteQuery = original })
	})
}

func TestDBQueryTool(t *testing.T) {
	args := map[string]any{"service_id": "e6ue9697jf", "query": "SELECT 1"}

	setupGetWithStatus := func(status api.DeployStatus) func(m *mocks.MockClientWithResponsesInterface) {
		return func(m *mocks.MockClientWithResponsesInterface) {
			expectResolve(m, "e6ue9697jf", nil, sampleService(func(s *api.Service) { s.Status = status }))
		}
	}

	// The SQL files are read from the working directory the cases run in
	// (withWorkingDir); anything outside it is off limits, even via symlink.
	// linkedWorkDir names the same directory through a symlink, the way /tmp
	// names /private/tmp on macOS.
	baseDir := t.TempDir()
	workDir := filepath.Join(baseDir, "project")
	linkedWorkDir := filepath.Join(baseDir, "linked")
	outsideDir := t.TempDir()
	writeFile := func(path string, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("failed to create directory: %v", err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatalf("failed to write file: %v", err)
		}
	}
	sqlFile := filepath.Join(workDir, "query.sql")
	writeFile(sqlFile, "SELECT * FROM users;\n")
	writeFile(filepath.Join(workDir, "migrations", "001_init.sql"), "CREATE TABLE users (id int);\n")
	writeFile(filepath.Join(workDir, "empty.sql"), "")
	outsideFile := filepath.Join(outsideDir, "secret.sql")
	writeFile(outsideFile, "SELECT 'secret';\n")
	if err := os.Symlink(outsideFile, filepath.Join(workDir, "escape.sql")); err != nil {
		t.Fatalf("failed to create symlink: %v", err)
	}
	if err := os.Symlink("query.sql", filepath.Join(workDir, "link.sql")); err != nil {
		t.Fatalf("failed to create symlink: %v", err)
	}
	if err := os.Symlink("project", linkedWorkDir); err != nil {
		t.Fatalf("failed to create symlink: %v", err)
	}
	inWorkDir := withWorkingDir(workDir)
	inLinkedWorkDir := withWorkingDir(linkedWorkDir)
	outsideMsg := func(path string) string {
		return "SQL file " + path + " is outside the working directory " + workDir
	}
	// fileArgs is what the handler builds from query.sql.
	fileArgs := common.ExecuteQueryArgs{
		Query:    "SELECT * FROM users;\n",
		Role:     "tsdbadmin",
		MaxRows:  config.DefaultMCPMaxRows,
		MaxBytes: mcpMaxResponseBytes,
	}

	const bothOrNeitherMsg = "exactly one of 'query' or 'file' must be provided"

	// The query is stubbed for the success cases below, so they reach the
	// handler's own output without a live database.
	result := &common.QueryResult{
		ResultSets: []common.ResultSet{{
			CommandTag:   "SELECT 1",
			Columns:      []common.Column{{Name: "id", Type: "int4"}},
			Rows:         [][]*string{{new("1")}},
			RowsAffected: 1,
		}},
		ExecutionTime: 12 * time.Millisecond,
	}
	wantResultSets := []any{map[string]any{
		"command_tag":   "SELECT 1",
		"columns":       []any{map[string]any{"name": "id", "type": "int4"}},
		"rows":          []any{[]any{"1"}},
		"rows_affected": json.Number("1"),
	}}
	wantResult := map[string]any{"result_sets": wantResultSets, "execution_time": "12ms"}

	// baseArgs is what the handler builds from a bare query, with the schema
	// defaults the SDK applies and the MCP-only response caps.
	baseArgs := common.ExecuteQueryArgs{
		Query:    "SELECT 1",
		Role:     "tsdbadmin",
		MaxRows:  config.DefaultMCPMaxRows,
		MaxBytes: mcpMaxResponseBytes,
	}

	primaryTarget := common.NewServiceConnectionTarget(sampleService())
	pooledService := sampleService(func(s *api.Service) {
		s.ConnectionPooler = &api.ConnectionPooler{
			Endpoint: &api.Endpoint{
				Host: new("e6ue9697jf.project.tsdb.cloud.timescale.com"),
				Port: new(6432),
			},
		}
	})
	replica := sampleReplica(func(r *api.ReadReplicaSet) { r.Status = api.ReadReplicaSetStatusActive })
	// A replica connects to its own endpoint with its primary's credentials.
	replicaTarget := common.NewReplicaConnectionTarget(replica, common.ServiceCredentials(sampleService()))
	branch := sampleBranch()

	runToolTests(t, []toolTest{
		{
			name:    "not logged in",
			tool:    toolDBQuery,
			args:    args,
			opts:    []runOption{withNotLoggedIn()},
			wantErr: notLoggedInMsg,
		},
		{
			// The service_id pattern is enforced by the SDK's schema validation,
			// before the handler runs, so no API call is registered.
			name:    "service id fails schema validation",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "not-an-id", "query": "SELECT 1"},
			wantErr: `validating "arguments": validating root: validating /properties/service_id: pattern: "not-an-id" does not match regular expression "^[a-z0-9]{10}$"`,
		},
		{
			name:    "negative timeout fails schema validation",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf", "query": "SELECT 1", "timeout_seconds": -1},
			wantErr: `validating "arguments": validating root: validating /properties/timeout_seconds: minimum: -1/1 is less than 0.000000`,
		},
		{
			name:    "neither query nor file",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf"},
			wantErr: bothOrNeitherMsg,
		},
		{
			name:    "both query and file",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf", "query": "SELECT 1", "file": "query.sql"},
			opts:    []runOption{inWorkDir},
			wantErr: bothOrNeitherMsg,
		},
		{
			// The client may be on another machine, so the server's files aren't
			// its own: the schema leaves file out and rejects it.
			name:    "file is rejected over HTTP",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf", "file": "query.sql"},
			opts:    []runOption{inWorkDir, withTransport(TransportHTTP)},
			wantErr: `validating "arguments": validating root: unexpected additional properties ["file"]`,
		},
		{
			name:    "query is required over HTTP",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf"},
			opts:    []runOption{withTransport(TransportHTTP)},
			wantErr: `validating "arguments": validating root: required: missing properties: ["query"]`,
		},
		{
			name:    "empty query over HTTP",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf", "query": ""},
			opts:    []runOption{withTransport(TransportHTTP)},
			wantErr: "'query' must be provided",
		},
		{
			name:    "relative path escaping the working directory",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf", "file": "../secret.sql"},
			opts:    []runOption{inWorkDir},
			wantErr: outsideMsg("../secret.sql"),
		},
		{
			name:    "absolute path outside the working directory",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf", "file": outsideFile},
			opts:    []runOption{inWorkDir},
			wantErr: outsideMsg(outsideFile),
		},
		{
			// A missing file outside gets the same error as an existing one, so
			// the error doesn't reveal what exists outside.
			name:    "missing file outside the working directory",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf", "file": filepath.Join(outsideDir, "nope.sql")},
			opts:    []runOption{inWorkDir},
			wantErr: outsideMsg(filepath.Join(outsideDir, "nope.sql")),
		},
		{
			// A missing file can't be resolved, so it's compared as given: named
			// the same way as the working directory, it's reported missing.
			name:    "missing file by absolute path within the working directory",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf", "file": filepath.Join(workDir, "nope.sql")},
			opts:    []runOption{inWorkDir},
			wantErr: "failed to read SQL file: openat nope.sql: no such file or directory",
		},
		{
			// Named through a different symlink than the working directory, a
			// missing file can't be matched to it, and is refused as outside.
			name:    "missing file named through a symlink to the working directory",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf", "file": filepath.Join(linkedWorkDir, "nope.sql")},
			opts:    []runOption{inWorkDir},
			wantErr: outsideMsg(filepath.Join(linkedWorkDir, "nope.sql")),
		},
		{
			// The home directory isn't the working directory, so a ~ path is
			// refused like any other path outside it.
			name: "home directory path outside the working directory",
			tool: toolDBQuery,
			args: map[string]any{"service_id": "e6ue9697jf", "file": "~/secret.sql"},
			opts: []runOption{inWorkDir, withSetup(func(t *testing.T) {
				t.Setenv("HOME", outsideDir)
			})},
			wantErr: outsideMsg("~/secret.sql"),
		},
		{
			// The path itself is inside, but os.Root won't follow the link out.
			name:    "symlink escaping the working directory",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf", "file": "escape.sql"},
			opts:    []runOption{inWorkDir},
			wantErr: "failed to read SQL file: openat escape.sql: path escapes from parent",
		},
		{
			name:    "missing SQL file",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf", "file": "nope.sql"},
			opts:    []runOption{inWorkDir},
			wantErr: "failed to read SQL file: openat nope.sql: no such file or directory",
		},
		{
			// Expanding them would let a tool argument read any variable in the
			// server's environment back out through the error.
			name: "environment variables in the file path are not expanded",
			tool: toolDBQuery,
			args: map[string]any{"service_id": "e6ue9697jf", "file": "$SQL_DIR/query.sql"},
			opts: []runOption{inWorkDir, withSetup(func(t *testing.T) {
				t.Setenv("SQL_DIR", workDir)
			})},
			wantErr: "failed to read SQL file: openat $SQL_DIR/query.sql: no such file or directory",
		},
		{
			name:    "empty SQL file",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf", "file": "empty.sql"},
			opts:    []runOption{inWorkDir},
			wantErr: "SQL file empty.sql is empty",
		},
		{
			// The file is read before the service is looked up, so reaching the
			// connection step proves its contents became the query.
			name:    "SQL file read then stops before connecting",
			tool:    toolDBQuery,
			args:    map[string]any{"service_id": "e6ue9697jf", "file": "query.sql"},
			opts:    []runOption{inWorkDir},
			mock:    setupGetWithStatus(api.DeployStatusREADY),
			wantErr: noEndpointMsg,
		},
		{
			name: "service lookup network error",
			tool: toolDBQuery,
			args: args,
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				m.EXPECT().ResolveRefWithResponse(validCtx, testProjectID, &api.ResolveRefParams{Ref: "e6ue9697jf"}).
					Return(nil, errors.New("connection refused"))
			},
			wantErr: "failed to resolve service or read replica set 'e6ue9697jf': connection refused",
		},
		{
			name: "service lookup API error",
			tool: toolDBQuery,
			args: args,
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveStatus(m, "e6ue9697jf", nil, http.StatusNotFound, &api.ClientError{Message: new("resource not found")})
			},
			wantErr: "service or read replica set 'e6ue9697jf' not found",
		},
		{
			name: "nil response body",
			tool: toolDBQuery,
			args: args,
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveStatus(m, "e6ue9697jf", nil, http.StatusOK, nil)
			},
			wantErr: "empty response from API",
		},
		{
			// The parent is fetched for its credentials, then the replica's own
			// status stops it: a replica set that isn't active isn't ready.
			name: "read replica resolves its parent",
			tool: toolDBQuery,
			args: map[string]any{"service_id": "u8me885b93", "query": "SELECT 1"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolve(m, "u8me885b93", nil, sampleReplica())
				expectGetService(m, "e6ue9697jf", sampleService())
			},
			wantErr: notReadyMsg,
		},
		{
			// The resolve endpoint also matches names, but the tools take IDs
			// only, so a service whose name looks like an ID isn't found by it.
			name: "a name match is not found",
			tool: toolDBQuery,
			args: map[string]any{"service_id": "mydatabase", "query": "SELECT 1"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolve(m, "mydatabase", nil, sampleService())
			},
			wantErr: "service or read replica set 'mydatabase' not found",
		},
		{
			// Branches are a preview, so without the gate a branch ID is
			// reported as not found, without mentioning branches.
			name: "branch not found without the experimental gate",
			tool: toolDBQuery,
			args: map[string]any{"service_id": "br4nch1d9x", "query": "SELECT 1"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolve(m, "br4nch1d9x", nil, sampleBranch())
			},
			wantErr: "service or read replica set 'br4nch1d9x' not found",
		},
		{
			// A branch is started with branch_start, not service_start.
			name: "paused branch points at branch_start",
			tool: toolDBQuery,
			args: map[string]any{"service_id": "br4nch1d9x", "query": "SELECT 1"},
			opts: []runOption{withExperimental()},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolve(m, "br4nch1d9x", nil, sampleBranch(branchStatus(api.DeployStatusPAUSED)))
			},
			wantErr: "branch is paused — start it with the branch_start tool",
		},
		{
			name: "provisioning branch points at branch_get",
			tool: toolDBQuery,
			args: map[string]any{"service_id": "br4nch1d9x", "query": "SELECT 1"},
			opts: []runOption{withExperimental()},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolve(m, "br4nch1d9x", nil, sampleBranch(branchStatus(api.DeployStatusQUEUED)))
			},
			wantErr: "branch is not ready — check its status with branch_get and try again",
		},
		{
			name: "read replica parent lookup fails",
			tool: toolDBQuery,
			args: map[string]any{"service_id": "u8me885b93", "query": "SELECT 1"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolve(m, "u8me885b93", nil, sampleReplica())
				m.EXPECT().GetServiceWithResponse(validCtx, testProjectID, "e6ue9697jf").
					Return(&api.GetServiceResponse{
						HTTPResponse: httpResponse(http.StatusNotFound),
						JSON4XX:      &api.ClientError{Message: new("service not found")},
					}, nil)
			},
			wantErr: `failed to fetch parent service "e6ue9697jf" for read replica: service not found`,
		},
		{
			name:    "service paused",
			tool:    toolDBQuery,
			args:    args,
			mock:    setupGetWithStatus(api.DeployStatusPAUSED),
			wantErr: pausedMsg,
		},
		{
			name:    "service pausing",
			tool:    toolDBQuery,
			args:    args,
			mock:    setupGetWithStatus(api.DeployStatusPAUSING),
			wantErr: pausedMsg,
		},
		{
			name:    "service not ready",
			tool:    toolDBQuery,
			args:    args,
			mock:    setupGetWithStatus(api.DeployStatusQUEUED),
			wantErr: notReadyMsg,
		},
		{
			name: "pooled without a pooler",
			tool: toolDBQuery,
			args: map[string]any{"service_id": "e6ue9697jf", "query": "SELECT 1", "pooled": true},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolve(m, "e6ue9697jf", nil, sampleService(func(s *api.Service) {
					s.Endpoint = &api.Endpoint{
						Host: new("e6ue9697jf.project.tsdb.cloud.timescale.com"),
						Port: new(5432),
					}
				}))
			},
			wantErr: "connection pooler not available for this service",
		},
		{
			// A query failure passes through handleDatabaseError unchanged.
			name:    "query fails",
			tool:    toolDBQuery,
			args:    args,
			opts:    []runOption{withExecuteQuery(primaryTarget, baseArgs, nil, errors.New("failed to connect to database: no route to host"))},
			mock:    setupGetWithStatus(api.DeployStatusREADY),
			wantErr: "failed to connect to database: no route to host",
		},
		{
			name:       "returns the result sets",
			tool:       toolDBQuery,
			args:       args,
			opts:       []runOption{withExecuteQuery(primaryTarget, baseArgs, result, nil)},
			mock:       setupGetWithStatus(api.DeployStatusREADY),
			wantOutput: wantResult,
		},
		{
			name: "passes parameters, role and pooling down to the query",
			tool: toolDBQuery,
			args: map[string]any{
				"service_id":      "e6ue9697jf",
				"query":           "SELECT $1::int",
				"parameters":      []any{"1"},
				"timeout_seconds": 60,
				"role":            "readonly",
				"pooled":          true,
			},
			opts: []runOption{withExecuteQuery(common.NewServiceConnectionTarget(pooledService), common.ExecuteQueryArgs{
				Query:      "SELECT $1::int",
				Parameters: []string{"1"},
				Role:       "readonly",
				Pooled:     true,
				MaxRows:    config.DefaultMCPMaxRows,
				MaxBytes:   mcpMaxResponseBytes,
			}, result, nil)},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolve(m, "e6ue9697jf", nil, pooledService)
			},
			wantOutput: wantResult,
		},
		{
			// The file's contents become the query text.
			name:       "runs the query read from a file",
			tool:       toolDBQuery,
			args:       map[string]any{"service_id": "e6ue9697jf", "file": "query.sql"},
			opts:       []runOption{inWorkDir, withExecuteQuery(primaryTarget, fileArgs, result, nil)},
			mock:       setupGetWithStatus(api.DeployStatusREADY),
			wantOutput: wantResult,
		},
		{
			name: "runs a file in a subdirectory of the working directory",
			tool: toolDBQuery,
			args: map[string]any{"service_id": "e6ue9697jf", "file": "./migrations/001_init.sql"},
			opts: []runOption{inWorkDir, withExecuteQuery(primaryTarget, common.ExecuteQueryArgs{
				Query:    "CREATE TABLE users (id int);\n",
				Role:     "tsdbadmin",
				MaxRows:  config.DefaultMCPMaxRows,
				MaxBytes: mcpMaxResponseBytes,
			}, result, nil)},
			mock:       setupGetWithStatus(api.DeployStatusREADY),
			wantOutput: wantResult,
		},
		{
			name:       "runs a file given by an absolute path within the working directory",
			tool:       toolDBQuery,
			args:       map[string]any{"service_id": "e6ue9697jf", "file": sqlFile},
			opts:       []runOption{inWorkDir, withExecuteQuery(primaryTarget, fileArgs, result, nil)},
			mock:       setupGetWithStatus(api.DeployStatusREADY),
			wantOutput: wantResult,
		},
		{
			// The working directory and the path may name the same place
			// through different symlinks, in either direction.
			name:       "runs a file named through a symlink to the working directory",
			tool:       toolDBQuery,
			args:       map[string]any{"service_id": "e6ue9697jf", "file": filepath.Join(linkedWorkDir, "query.sql")},
			opts:       []runOption{inWorkDir, withExecuteQuery(primaryTarget, fileArgs, result, nil)},
			mock:       setupGetWithStatus(api.DeployStatusREADY),
			wantOutput: wantResult,
		},
		{
			name:       "runs a file when the working directory is named through a symlink",
			tool:       toolDBQuery,
			args:       map[string]any{"service_id": "e6ue9697jf", "file": sqlFile},
			opts:       []runOption{inLinkedWorkDir, withExecuteQuery(primaryTarget, fileArgs, result, nil)},
			mock:       setupGetWithStatus(api.DeployStatusREADY),
			wantOutput: wantResult,
		},
		{
			name:       "follows a symlink that stays within the working directory",
			tool:       toolDBQuery,
			args:       map[string]any{"service_id": "e6ue9697jf", "file": "link.sql"},
			opts:       []runOption{inWorkDir, withExecuteQuery(primaryTarget, fileArgs, result, nil)},
			mock:       setupGetWithStatus(api.DeployStatusREADY),
			wantOutput: wantResult,
		},
		{
			name:       "runs the query over HTTP",
			tool:       toolDBQuery,
			args:       args,
			opts:       []runOption{withTransport(TransportHTTP), withExecuteQuery(primaryTarget, baseArgs, result, nil)},
			mock:       setupGetWithStatus(api.DeployStatusREADY),
			wantOutput: wantResult,
		},
		{
			// db_query isn't a read-only gated tool: the mode opens the session
			// read-only rather than refusing the call.
			name: "read-only all runs the query in a read-only session",
			tool: toolDBQuery,
			args: args,
			opts: []runOption{
				withConfig(map[string]any{"read_only": "all"}),
				withExecuteQuery(primaryTarget, common.ExecuteQueryArgs{
					Query:    "SELECT 1",
					Role:     "tsdbadmin",
					ReadOnly: true,
					MaxRows:  config.DefaultMCPMaxRows,
					MaxBytes: mcpMaxResponseBytes,
				}, result, nil),
			},
			mock:       setupGetWithStatus(api.DeployStatusREADY),
			wantOutput: wantResult,
		},
		{
			name: "mcp_max_rows caps the rows per result set",
			tool: toolDBQuery,
			args: args,
			opts: []runOption{
				withConfig(map[string]any{"mcp_max_rows": 250}),
				withExecuteQuery(primaryTarget, common.ExecuteQueryArgs{
					Query:    "SELECT 1",
					Role:     "tsdbadmin",
					MaxRows:  250,
					MaxBytes: mcpMaxResponseBytes,
				}, result, nil),
			},
			mock:       setupGetWithStatus(api.DeployStatusREADY),
			wantOutput: wantResult,
		},
		{
			// A config-file or TIGER_MCP_MAX_ROWS value bypasses `tiger config
			// set` validation, so a non-positive one can reach the handler and
			// must fall back to the default rather than meaning "no cap".
			name: "non-positive mcp_max_rows falls back to the default",
			tool: toolDBQuery,
			args: args,
			opts: []runOption{
				withConfig(map[string]any{"mcp_max_rows": 0}),
				withExecuteQuery(primaryTarget, baseArgs, result, nil),
			},
			mock:       setupGetWithStatus(api.DeployStatusREADY),
			wantOutput: wantResult,
		},
		{
			// A truncated result carries the notice naming the configured cap.
			name: "truncated results carry an actionable notice",
			tool: toolDBQuery,
			args: args,
			opts: []runOption{withExecuteQuery(primaryTarget, baseArgs, &common.QueryResult{
				ResultSets: []common.ResultSet{{
					CommandTag:   "SELECT 100",
					Columns:      []common.Column{{Name: "id", Type: "int4"}},
					Rows:         [][]*string{{new("1")}},
					RowsAffected: 5000,
					Truncated:    true,
				}},
				ExecutionTime: 12 * time.Millisecond,
				Truncated:     true,
			}, nil)},
			mock: setupGetWithStatus(api.DeployStatusREADY),
			wantOutput: map[string]any{
				"result_sets": []any{map[string]any{
					"command_tag":   "SELECT 100",
					"columns":       []any{map[string]any{"name": "id", "type": "int4"}},
					"rows":          []any{[]any{"1"}},
					"rows_affected": json.Number("5000"),
					"truncated":     true,
				}},
				"execution_time": "12ms",
				"truncated":      true,
				"notice": "Results were truncated to limit the amount of data returned (the configured mcp_max_rows=100 per result set, " +
					"plus an overall response size cap). More rows exist. Do the work in the database instead of re-running this query: " +
					"aggregate (GROUP BY, COUNT, SUM, AVG), filter (WHERE), or paginate (LIMIT/OFFSET).",
			},
		},
		{
			// The replica has no pooler, so the warning rides along with a
			// successful result — the one path it is ever visible on.
			name: "read replica without a pooler warns alongside the results",
			tool: toolDBQuery,
			args: map[string]any{"service_id": "u8me885b93", "query": "SELECT 1", "pooled": true},
			opts: []runOption{withExecuteQuery(replicaTarget, common.ExecuteQueryArgs{
				Query:    "SELECT 1",
				Role:     "tsdbadmin",
				Pooled:   true,
				MaxRows:  config.DefaultMCPMaxRows,
				MaxBytes: mcpMaxResponseBytes,
			}, result, nil)},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolve(m, "u8me885b93", nil, replica)
				expectGetService(m, "e6ue9697jf", sampleService())
			},
			wantOutput: map[string]any{
				"result_sets":    wantResultSets,
				"execution_time": "12ms",
				"warning":        `read replica "replica-service" has no connection pooler; connecting directly instead`,
			},
		},
		{
			name: "runs the query on a branch",
			tool: toolDBQuery,
			args: map[string]any{"service_id": "br4nch1d9x", "query": "SELECT 1"},
			opts: []runOption{withExperimental(), withExecuteQuery(common.NewBranchConnectionTarget(branch), baseArgs, result, nil)},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolve(m, "br4nch1d9x", nil, branch)
			},
			wantOutput: wantResult,
		},
	})
}
