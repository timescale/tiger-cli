package cmd

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/timescale/tiger-cli/internal/api"
	"github.com/timescale/tiger-cli/internal/api/mocks"
	"github.com/timescale/tiger-cli/internal/common"
)

func TestServiceForkCmd(t *testing.T) {
	// The default request sent by `service fork <id>`, which forks at the
	// current state.
	baseReq := api.ForkServiceCreate{
		ForkStrategy:   api.ForkStrategyNOW,
		EnvironmentTag: new(api.EnvironmentTagDEV),
	}

	forked := sampleService(func(s *api.Service) {
		s.ServiceID = "svc-67890"
		s.Name = "test-service-fork"
	})

	// Env rendering of the forked service, for cases where the table would be
	// noise. The endpoint host comes from sampleService.
	forkedEnv := `PGHOST=svc-12345.project.tsdb.cloud.timescale.com
PGPORT=5432
PGDATABASE=tsdb
PGUSER=tsdbadmin
`

	// stderr for --no-wait --no-set-default fork variants, which differ only
	// in the strategy description of the first line.
	noWaitStderr := func(firstLine string) string {
		return firstLine + `
Service ID: svc-67890
Service is being forked. Use 'tiger service list' to check status.
`
	}

	runCmdTests(t, []cmdTest{
		{
			// The platform and IOPS are a preview, so their help text is gated.
			name:       "help omits the platform and IOPS",
			args:       []string{"service", "fork", "--help"},
			wantStdout: matchHelp("You can override any of these defaults", "platform", "IOPS", "--iops"),
		},
		{
			name: "experimental help says the fork keeps the source's platform",
			args: []string{"service", "fork", "--help"},
			opts: []runOption{withEnv("TIGER_EXPERIMENTAL", "true")},
			wantStdout: matchHelp(`The fork is always created on the same platform as the source service, so custom
--cpu and --memory values must be valid for that platform.`),
		},
		{
			name: "experimental help says the fork inherits the source's IOPS",
			args: []string{"service", "fork", "--help"},
			opts: []runOption{withEnv("TIGER_EXPERIMENTAL", "true")},
			wantStdout: matchHelp(`The allowed --iops values depend on your plan, the service's platform, and its
CPU/memory allocation. See the Tiger Data documentation for details. If --iops
is not given, the fork inherits the source service's IOPS.`),
		},
		{
			name:    "multiple timing flags",
			args:    []string{"service", "fork", "svc-12345", "--last-snapshot", "--to-timestamp", "2025-01-15T10:30:00Z"},
			wantErr: "if any flags in the group [now last-snapshot to-timestamp] are set none of the others can be; [last-snapshot to-timestamp] were all set",
		},
		{
			name:    "hidden --now combined with another timing flag",
			args:    []string{"service", "fork", "svc-12345", "--now", "--last-snapshot"},
			wantErr: "if any flags in the group [now last-snapshot to-timestamp] are set none of the others can be; [last-snapshot now] were all set",
		},
		{
			name:    "unparseable timestamp",
			args:    []string{"service", "fork", "svc-12345", "--to-timestamp", "not-a-timestamp"},
			wantErr: "invalid argument \"not-a-timestamp\" for \"--to-timestamp\" flag: invalid time format `not-a-timestamp` must be one of: `2006-01-02T15:04:05Z07:00`",
		},
		{
			// --iops is a preview flag, so without the gate it doesn't exist.
			name:    "iops flag rejected without experimental",
			args:    []string{"service", "fork", "svc-12345", "--iops", "12000"},
			wantErr: "unknown flag: --iops",
		},
		{
			name:    "invalid environment",
			args:    []string{"service", "fork", "svc-12345", "--environment", "staging"},
			wantErr: "environment must be one of: DEV, PROD (got 'STAGING')",
		},
		{
			name:    "not logged in",
			args:    []string{"service", "fork", "svc-12345"},
			opts:    []runOption{withNotLoggedIn()},
			wantErr: notLoggedInMsg,
		},
		{
			name:    "read-only all refuses",
			args:    []string{"service", "fork", "svc-12345"},
			opts:    []runOption{withConfig(map[string]any{"read_only": "all"})},
			wantErr: "this operation is not allowed in read-only mode",
		},
		{
			// prod gates fork on the tag requested for the fork, not the
			// source's: forking a PROD source reads production without
			// changing it, so only the fork's own tag matters.
			name:    "read-only prod refuses requested PROD",
			args:    []string{"service", "fork", "svc-12345", "--environment", "PROD"},
			opts:    []runOption{withConfig(map[string]any{"read_only": "prod"})},
			wantErr: `this operation is not allowed on services tagged PROD while read_only is set to "prod"`,
		},
		{
			name: "read-only prod allows requested DEV",
			args: []string{"service", "fork", "svc-12345", "--environment", "DEV", "--no-wait", "--no-set-default", "-o", "env"},
			opts: []runOption{withConfig(map[string]any{"read_only": "prod"})},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService())
				m.EXPECT().ForkServiceWithResponse(validCtx, testProjectID, "svc-12345", baseReq).
					Return(&api.ForkServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &forked,
					}, nil)
			},
			wantStdout: forkedEnv,
			wantStderr: noWaitStderr("Forking service 'test-service' (svc-12345) at current state..."),
		},
		{
			name:    "missing service id",
			args:    []string{"service", "fork"},
			wantErr: "service name or ID is required. Provide it as an argument or set a default with 'tiger config set service_id <service-id>'",
		},
		{
			name: "ambiguous name refused",
			args: []string{"service", "fork", "my-api-db"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRefStatus(m, "my-api-db", http.StatusBadRequest, &api.Error{Message: new("ambiguous service name matches multiple services")})
			},
			wantErr: "ambiguous service name matches multiple services\nRun 'tiger service list' to find the ID you want",
			checks:  []checkFunc{checkExitCode(common.ExitInvalidParameters)},
		},
		{
			// The combination is validated against the source's platform, which
			// the fork inherits, so the source is fetched first.
			name: "invalid cpu/memory combination",
			args: []string{"service", "fork", "svc-12345", "--cpu", "3", "--memory", "1"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService())
			},
			wantErr: "invalid CPU/Memory combination. Allowed combinations: shared/shared, 0.5 CPU/2 GB, 1 CPU/4 GB, 2 CPU/8 GB, 4 CPU/16 GB, 8 CPU/32 GB, 16 CPU/64 GB, 32 CPU/128 GB",
		},
		{
			// Not gated on experimental: only a fluid source gets these.
			name: "fluid source rejects a standard combination",
			args: []string{"service", "fork", "svc-12345", "--cpu", "2", "--memory", "8"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService(fluidPlatform))
			},
			wantErr: "invalid CPU/Memory combination. Allowed combinations: 0.25 CPU/2 GB, 0.5 CPU/4 GB, 1 CPU/8 GB, 2 CPU/16 GB, 4 CPU/32 GB, 8 CPU/64 GB, 16 CPU/128 GB, 32 CPU/256 GB",
		},
		{
			name: "network error",
			args: []string{"service", "fork", "svc-12345"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService())
				m.EXPECT().ForkServiceWithResponse(validCtx, testProjectID, "svc-12345", baseReq).
					Return(nil, errors.New("connection refused"))
			},
			wantErr:    "failed to fork service: connection refused",
			wantStderr: "Forking service 'test-service' (svc-12345) at current state...\nError: failed to fork service: connection refused\n",
		},
		{
			name: "API error",
			args: []string{"service", "fork", "svc-12345"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService())
				m.EXPECT().ForkServiceWithResponse(validCtx, testProjectID, "svc-12345", baseReq).
					Return(&api.ForkServiceResponse{
						HTTPResponse: httpResponse(http.StatusNotFound),
						JSON4XX:      &api.Error{Message: new("service not found")},
					}, nil)
			},
			wantErr:    "service not found",
			wantStderr: "Forking service 'test-service' (svc-12345) at current state...\nError: service not found\n",
			checks:     []checkFunc{checkExitCode(common.ExitServiceNotFound)},
		},
		{
			name: "nil response body",
			args: []string{"service", "fork", "svc-12345"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService())
				m.EXPECT().ForkServiceWithResponse(validCtx, testProjectID, "svc-12345", baseReq).
					Return(&api.ForkServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
					}, nil)
			},
			wantErr:    "empty response from API",
			wantStderr: "Forking service 'test-service' (svc-12345) at current state...\nError: empty response from API\n",
		},
		{
			name: "default strategy success with wait",
			args: []string{"service", "fork", "svc-12345"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService())
				pwForked := sampleService(func(s *api.Service) {
					s.ServiceID = "svc-67890"
					s.Name = "test-service-fork"
					s.InitialPassword = new("fork-pass-123")
				})
				m.EXPECT().ForkServiceWithResponse(validCtx, testProjectID, "svc-12345", baseReq).
					Return(&api.ForkServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &pwForked,
					}, nil)
			},
			wantStdout: sampleForkedServiceTable,
			wantStderr: `Forking service 'test-service' (svc-12345) at current state...
Service ID: svc-67890
Password saved to system keyring
Default service set to svc-67890.
Waiting for fork to be ready (timeout: 30m0s)...
Service is ready.
Connect with: tiger db psql
`,
			checks: []checkFunc{
				checkDefaultService("svc-67890"),
				checkStoredPassword("svc-67890", "fork-pass-123"),
			},
		},
		{
			name: "source service id from config",
			args: []string{"service", "fork", "--no-wait", "--no-set-default", "-o", "env"},
			opts: []runOption{withConfig(map[string]any{"service_id": "svc-12345"})},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService())
				m.EXPECT().ForkServiceWithResponse(validCtx, testProjectID, "svc-12345", baseReq).
					Return(&api.ForkServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &forked,
					}, nil)
			},
			wantStdout: forkedEnv,
			wantStderr: noWaitStderr("Forking service 'test-service' (svc-12345) at current state..."),
			checks:     []checkFunc{checkDefaultService("svc-12345")},
		},
		{
			// --now is hidden but still accepted, since it used to be required.
			name: "hidden --now flag",
			args: []string{"service", "fork", "svc-12345", "--now", "--no-wait", "--no-set-default", "-o", "env"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService())
				m.EXPECT().ForkServiceWithResponse(validCtx, testProjectID, "svc-12345", baseReq).
					Return(&api.ForkServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &forked,
					}, nil)
			},
			wantStdout: forkedEnv,
			wantStderr: noWaitStderr("Forking service 'test-service' (svc-12345) at current state..."),
		},
		{
			name: "last snapshot strategy",
			args: []string{"service", "fork", "svc-12345", "--last-snapshot", "--no-wait", "--no-set-default", "-o", "env"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService())
				m.EXPECT().ForkServiceWithResponse(validCtx, testProjectID, "svc-12345", api.ForkServiceCreate{
					ForkStrategy:   api.ForkStrategyLASTSNAPSHOT,
					EnvironmentTag: new(api.EnvironmentTagDEV),
				}).Return(&api.ForkServiceResponse{
					HTTPResponse: httpResponse(http.StatusAccepted),
					JSON202:      &forked,
				}, nil)
			},
			wantStdout: forkedEnv,
			wantStderr: noWaitStderr("Forking service 'test-service' (svc-12345) at last snapshot..."),
		},
		{
			name: "to-timestamp strategy",
			args: []string{"service", "fork", "svc-12345", "--to-timestamp", "2025-01-15T10:30:00Z", "--no-wait", "--no-set-default", "-o", "env"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService())
				m.EXPECT().ForkServiceWithResponse(validCtx, testProjectID, "svc-12345", api.ForkServiceCreate{
					ForkStrategy:   api.ForkStrategyPITR,
					TargetTime:     new(time.Date(2025, 1, 15, 10, 30, 0, 0, time.UTC)),
					EnvironmentTag: new(api.EnvironmentTagDEV),
				}).Return(&api.ForkServiceResponse{
					HTTPResponse: httpResponse(http.StatusAccepted),
					JSON202:      &forked,
				}, nil)
			},
			wantStdout: forkedEnv,
			wantStderr: noWaitStderr("Forking service 'test-service' (svc-12345) at point-in-time: 2025-01-15T10:30:00Z..."),
		},
		{
			name: "custom name environment and resources",
			args: []string{
				"service", "fork", "svc-12345", "--name", "my-fork",
				"--cpu", "2", "--memory", "8", "--environment", "prod",
				"--no-wait", "--no-set-default", "-o", "env",
			},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService())
				m.EXPECT().ForkServiceWithResponse(validCtx, testProjectID, "svc-12345", api.ForkServiceCreate{
					ForkStrategy:   api.ForkStrategyNOW,
					Name:           new("my-fork"),
					CPUMillis:      new("2000"),
					MemoryGbs:      new("8"),
					EnvironmentTag: new(api.EnvironmentTagPROD),
				}).Return(&api.ForkServiceResponse{
					HTTPResponse: httpResponse(http.StatusAccepted),
					JSON202:      &forked,
				}, nil)
			},
			wantStdout: forkedEnv,
			wantStderr: noWaitStderr("Forking service 'test-service' (svc-12345) to 'my-fork' at current state..."),
		},
		{
			name: "fluid source cpu only auto-configures memory",
			args: []string{"service", "fork", "svc-12345", "--cpu", "2", "--no-wait", "--no-set-default", "-o", "env"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService(fluidPlatform))
				m.EXPECT().ForkServiceWithResponse(validCtx, testProjectID, "svc-12345", api.ForkServiceCreate{
					ForkStrategy:   api.ForkStrategyNOW,
					CPUMillis:      new("2000"),
					MemoryGbs:      new("16"),
					EnvironmentTag: new(api.EnvironmentTagDEV),
				}).Return(&api.ForkServiceResponse{
					HTTPResponse: httpResponse(http.StatusAccepted),
					JSON202:      &forked,
				}, nil)
			},
			wantStdout: forkedEnv,
			wantStderr: noWaitStderr("Forking service 'test-service' (svc-12345) at current state..."),
		},
		{
			name: "fractional cores",
			args: []string{"service", "fork", "svc-12345", "--cpu", "0.5", "--no-wait", "--no-set-default", "-o", "env"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService())
				m.EXPECT().ForkServiceWithResponse(validCtx, testProjectID, "svc-12345", api.ForkServiceCreate{
					ForkStrategy:   api.ForkStrategyNOW,
					CPUMillis:      new("500"),
					MemoryGbs:      new("2"),
					EnvironmentTag: new(api.EnvironmentTagDEV),
				}).Return(&api.ForkServiceResponse{
					HTTPResponse: httpResponse(http.StatusAccepted),
					JSON202:      &forked,
				}, nil)
			},
			wantStdout: forkedEnv,
			wantStderr: noWaitStderr("Forking service 'test-service' (svc-12345) at current state..."),
		},
		{
			// Millicores are deprecated but still accepted for backwards
			// compatibility.
			name: "deprecated millicores",
			args: []string{"service", "fork", "svc-12345", "--cpu", "500", "--no-wait", "--no-set-default", "-o", "env"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService())
				m.EXPECT().ForkServiceWithResponse(validCtx, testProjectID, "svc-12345", api.ForkServiceCreate{
					ForkStrategy:   api.ForkStrategyNOW,
					CPUMillis:      new("500"),
					MemoryGbs:      new("2"),
					EnvironmentTag: new(api.EnvironmentTagDEV),
				}).Return(&api.ForkServiceResponse{
					HTTPResponse: httpResponse(http.StatusAccepted),
					JSON202:      &forked,
				}, nil)
			},
			wantStdout: forkedEnv,
			wantStderr: noWaitStderr("Forking service 'test-service' (svc-12345) at current state..."),
		},
		{
			// The API validates the IOPS value, so it's sent as given.
			name: "experimental iops mapped to request and shown in output",
			args: []string{"service", "fork", "svc-12345", "--iops", "12000", "--no-wait", "--no-set-default"},
			opts: []runOption{withEnv("TIGER_EXPERIMENTAL", "true")},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRef(m, "svc-12345", sampleService(fluidPlatform))
				req := baseReq
				req.Iops = new(12000)
				forkedFluid := sampleService(fluidPlatform, withIOPS(12000), func(s *api.Service) {
					s.ServiceID = "svc-67890"
					s.Name = "test-service-fork"
				})
				m.EXPECT().ForkServiceWithResponse(validCtx, testProjectID, "svc-12345", req).
					Return(&api.ForkServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &forkedFluid,
					}, nil)
			},
			wantStdout: `┌───────────────────┬─────────────────────────────────────────────────────────────────────────────────────────────┐
│     PROPERTY      │                                            VALUE                                            │
├───────────────────┼─────────────────────────────────────────────────────────────────────────────────────────────┤
│ Service ID        │ svc-67890                                                                                   │
│ Name              │ test-service-fork                                                                           │
│ Status            │ READY                                                                                       │
│ Platform          │ FLUID                                                                                       │
│ Type              │ TIMESCALEDB                                                                                 │
│ Region            │ us-east-1                                                                                   │
│ CPU               │ 1 core                                                                                      │
│ Memory            │ 4 GB                                                                                        │
│ IOPS              │ 12000                                                                                       │
│ Storage           │ 843.5 GB used                                                                               │
│ Created           │ 2025-01-15 10:30:00 UTC                                                                     │
│ Direct Endpoint   │ svc-12345.project.tsdb.cloud.timescale.com:5432                                             │
│ Connection String │ postgresql://tsdbadmin@svc-12345.project.tsdb.cloud.timescale.com:5432/tsdb?sslmode=require │
│ Console URL       │ https://console.cloud.tigerdata.com/projects/test-project-123/services/svc-67890/overview   │
└───────────────────┴─────────────────────────────────────────────────────────────────────────────────────────────┘
`,
			wantStderr: noWaitStderr("Forking service 'test-service' (svc-12345) at current state..."),
		},
	})
}

// sampleForkedServiceTable is the table rendering of sampleService with
// ServiceID svc-67890 and Name test-service-fork.
const sampleForkedServiceTable = `┌───────────────────┬─────────────────────────────────────────────────────────────────────────────────────────────┐
│     PROPERTY      │                                            VALUE                                            │
├───────────────────┼─────────────────────────────────────────────────────────────────────────────────────────────┤
│ Service ID        │ svc-67890                                                                                   │
│ Name              │ test-service-fork                                                                           │
│ Status            │ READY                                                                                       │
│ Type              │ TIMESCALEDB                                                                                 │
│ Region            │ us-east-1                                                                                   │
│ CPU               │ 1 core                                                                                      │
│ Memory            │ 4 GB                                                                                        │
│ Storage           │ 843.5 GB used                                                                               │
│ Created           │ 2025-01-15 10:30:00 UTC                                                                     │
│ Direct Endpoint   │ svc-12345.project.tsdb.cloud.timescale.com:5432                                             │
│ Connection String │ postgresql://tsdbadmin@svc-12345.project.tsdb.cloud.timescale.com:5432/tsdb?sslmode=require │
│ Console URL       │ https://console.cloud.tigerdata.com/projects/test-project-123/services/svc-67890/overview   │
└───────────────────┴─────────────────────────────────────────────────────────────────────────────────────────────┘
`
