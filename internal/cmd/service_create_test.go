package cmd

import (
	"errors"
	"net/http"
	"testing"

	"github.com/timescale/tiger-cli/internal/api"
	"github.com/timescale/tiger-cli/internal/api/mocks"
	"github.com/timescale/tiger-cli/internal/common"
	"github.com/timescale/tiger-cli/internal/config"
)

// withGenerateServiceName pins the otherwise random auto-generated service
// name, so the request that carries it can be asserted exactly.
func withGenerateServiceName(name string) runOption {
	return withSetup(func(t *testing.T) {
		original := common.GenerateServiceName
		common.GenerateServiceName = func() string { return name }
		t.Cleanup(func() { common.GenerateServiceName = original })
	})
}

func TestServiceCreateCmd(t *testing.T) {
	// The default request sent when only --name is provided.
	baseReq := api.ServiceCreate{
		Name:           "test-service",
		ReplicaCount:   new(0),
		EnvironmentTag: new(api.EnvironmentTagDEV),
	}

	svc := sampleService()
	experimental := withEnv("TIGER_EXPERIMENTAL", "true")

	runCmdTests(t, []cmdTest{
		{
			// The fluid platform and IOPS are a preview, so their help text is gated.
			name:       "help omits the fluid platform and IOPS",
			args:       []string{"service", "create", "--help"},
			wantStdout: matchHelp("Allowed CPU/Memory Configurations:", "fluid", "IOPS", "--iops"),
		},
		{
			name: "experimental help lists the fluid platform configurations",
			args: []string{"service", "create", "--help"},
			opts: []runOption{experimental},
			wantStdout: matchHelp(`Allowed CPU/Memory Configurations (fluid platform):
  0.25 CPU / 2GB  |  0.5 CPU / 4GB  |  1 CPU / 8GB     |  2 CPU / 16GB
  4 CPU / 32GB    |  8 CPU / 64GB   |  16 CPU / 128GB  |  32 CPU / 256GB`),
		},
		{
			name: "experimental help says where to find the allowed IOPS values",
			args: []string{"service", "create", "--help"},
			opts: []runOption{experimental},
			wantStdout: matchHelp(`The allowed --iops values depend on your plan, the service's platform, and its
CPU/memory allocation. See the Tiger Data documentation for details. If --iops
is not given, the service gets the baseline IOPS for your plan and its CPU
allocation.`),
		},
		{
			name: "experimental help describes the fluid platform's defaults",
			args: []string{"service", "create", "--help"},
			opts: []runOption{experimental},
			wantStdout: matchHelp(`Services on the fluid platform (--platform fluid) are created with
0.25 CPU / 2 GB memory by default.`),
		},
		{
			name:    "invalid addon",
			args:    []string{"service", "create", "--name", "test-service", "--addons", "invalid-addon"},
			wantErr: "invalid add-on 'invalid-addon'. Valid add-ons: time-series, or 'none' for PostgreSQL-only",
		},
		{
			name:    "negative replica count",
			args:    []string{"service", "create", "--name", "test-service", "--replicas=-1"},
			wantErr: "replica count must be non-negative (--replicas)",
		},
		{
			name:    "invalid environment",
			args:    []string{"service", "create", "--name", "test-service", "--environment", "staging"},
			wantErr: "environment must be one of: DEV, PROD (got 'STAGING')",
		},
		{
			// --platform is a preview flag, so without the gate it doesn't exist.
			name:    "platform flag rejected without experimental",
			args:    []string{"service", "create", "--name", "test-service", "--platform", "fluid"},
			wantErr: "unknown flag: --platform",
		},
		{
			// --iops is a preview flag, so without the gate it doesn't exist.
			name:    "iops flag rejected without experimental",
			args:    []string{"service", "create", "--name", "test-service", "--iops", "12000"},
			wantErr: "unknown flag: --iops",
		},
		{
			name:    "invalid platform",
			args:    []string{"service", "create", "--name", "test-service", "--platform", "hybrid"},
			opts:    []runOption{experimental},
			wantErr: "platform must be one of: standard, fluid (got 'hybrid')",
		},
		{
			name:    "invalid cpu/memory combination",
			args:    []string{"service", "create", "--name", "test-service", "--cpu", "3", "--memory", "8"},
			wantErr: "invalid CPU/Memory combination. Allowed combinations: shared/shared, 0.5 CPU/2 GB, 1 CPU/4 GB, 2 CPU/8 GB, 4 CPU/16 GB, 8 CPU/32 GB, 16 CPU/64 GB, 32 CPU/128 GB",
		},
		{
			name:    "fluid platform rejects a standard cpu/memory combination",
			args:    []string{"service", "create", "--name", "test-service", "--platform", "fluid", "--cpu", "1", "--memory", "4"},
			opts:    []runOption{experimental},
			wantErr: "invalid CPU/Memory combination. Allowed combinations: 0.25 CPU/2 GB, 0.5 CPU/4 GB, 1 CPU/8 GB, 2 CPU/16 GB, 4 CPU/32 GB, 8 CPU/64 GB, 16 CPU/128 GB, 32 CPU/256 GB",
		},
		{
			name:    "unparseable wait timeout",
			args:    []string{"service", "create", "--name", "test-service", "--wait-timeout", "invalid"},
			wantErr: `invalid argument "invalid" for "--wait-timeout" flag: must be a duration like "30s" or "5m"`,
		},
		{
			name:    "zero wait timeout",
			args:    []string{"service", "create", "--name", "test-service", "--wait-timeout", "0s"},
			wantErr: "wait timeout must be positive, got 0s",
		},
		{
			name:    "negative wait timeout",
			args:    []string{"service", "create", "--name", "test-service", "--wait-timeout=-30m"},
			wantErr: "wait timeout must be positive, got -30m0s",
		},
		{
			name:    "not logged in",
			args:    []string{"service", "create", "--name", "test-service"},
			opts:    []runOption{withNotLoggedIn()},
			wantErr: notLoggedInMsg,
		},
		{
			name:    "read-only all refuses",
			args:    []string{"service", "create", "--name", "test-service"},
			opts:    []runOption{withConfig(map[string]any{"read_only": "all"})},
			wantErr: "this operation is not allowed in read-only mode",
		},
		{
			// prod gates create on the tag it is about to request rather than
			// on any existing service, so no fetch happens: allowing the
			// create would produce a service the same mode then refuses to
			// stop, resize, or delete.
			name:    "read-only prod refuses requested PROD",
			args:    []string{"service", "create", "--name", "test-service", "--environment", "PROD"},
			opts:    []runOption{withConfig(map[string]any{"read_only": "prod"})},
			wantErr: `this operation is not allowed on services tagged PROD while read_only is set to "prod"`,
		},
		{
			name: "read-only prod allows requested DEV",
			args: []string{"service", "create", "--name", "test-service", "--environment", "DEV", "--no-wait"},
			opts: []runOption{withConfig(map[string]any{"read_only": "prod"})},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &svc,
					}, nil)
			},
			wantStdout: sampleServiceCreateTable,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Default service set to svc-12345.
Service is being created. Use 'tiger service list' to check status.
`,
			checks: []checkFunc{checkDefaultService("svc-12345")},
		},
		{
			name: "network error",
			args: []string{"service", "create", "--name", "test-service"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(nil, errors.New("connection refused"))
			},
			wantErr:    "failed to create service: connection refused",
			wantStderr: "Creating service 'test-service'...\nError: failed to create service: connection refused\n",
		},
		{
			name: "API error",
			args: []string{"service", "create", "--name", "test-service"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusBadRequest),
						JSON4XX:      &api.Error{Message: new("service limit reached")},
					}, nil)
			},
			wantErr:    "service limit reached",
			wantStderr: "Creating service 'test-service'...\nError: service limit reached\n",
			checks:     []checkFunc{checkExitCode(common.ExitInvalidParameters)},
		},
		{
			name: "nil response body",
			args: []string{"service", "create", "--name", "test-service"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
					}, nil)
			},
			wantErr:    "empty response from API",
			wantStderr: "Creating service 'test-service'...\nError: empty response from API\n",
		},
		{
			name: "success with wait, service immediately ready",
			args: []string{"service", "create", "--name", "test-service"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &svc,
					}, nil)
			},
			wantStdout: sampleServiceCreateTable,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Default service set to svc-12345.
Waiting for service to be ready (timeout: 30m0s)...
Service is ready.
`,
			checks: []checkFunc{checkDefaultService("svc-12345")},
		},
		{
			name: "initial password saved to keyring",
			args: []string{"service", "create", "--name", "test-service"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				pwSvc := sampleService(func(s *api.Service) {
					s.InitialPassword = new("init-pass-123")
				})
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &pwSvc,
					}, nil)
			},
			wantStdout: sampleServiceCreateTable,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Password saved to system keyring
Default service set to svc-12345.
Waiting for service to be ready (timeout: 30m0s)...
Service is ready.
Connect with: tiger db psql
`,
			checks: []checkFunc{checkStoredPassword("svc-12345", "init-pass-123")},
		},
		{
			name: "no set default",
			args: []string{"service", "create", "--name", "test-service", "--no-set-default"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				pwSvc := sampleService(func(s *api.Service) {
					s.InitialPassword = new("init-pass-123")
				})
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &pwSvc,
					}, nil)
			},
			wantStdout: sampleServiceCreateTable,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Password saved to system keyring
Waiting for service to be ready (timeout: 30m0s)...
Service is ready.
Connect with: tiger db psql svc-12345
`,
			checks: []checkFunc{checkDefaultService("")},
		},
		{
			name: "no wait",
			args: []string{"service", "create", "--name", "test-service", "--no-wait"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &svc,
					}, nil)
			},
			wantStdout: sampleServiceCreateTable,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Default service set to svc-12345.
Service is being created. Use 'tiger service list' to check status.
`,
			checks: []checkFunc{checkDefaultService("svc-12345")},
		},
		{
			name:     "wait polls until ready",
			synctest: true,
			args:     []string{"service", "create", "--name", "test-service"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				queued := sampleService(func(s *api.Service) {
					s.Status = api.DeployStatusQUEUED
				})
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &queued,
					}, nil)
				ready := sampleService()
				m.EXPECT().GetServiceWithResponse(validCtx, testProjectID, "svc-12345").
					Return(&api.GetServiceResponse{
						HTTPResponse: httpResponse(http.StatusOK),
						JSON200:      &ready,
					}, nil)
			},
			wantStdout: sampleServiceCreateTable,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Default service set to svc-12345.
Waiting for service to be ready (timeout: 30m0s)...
⢎  Service status: QUEUED
Service is ready.
`,
		},
		{
			name:     "wait timeout",
			synctest: true,
			args:     []string{"service", "create", "--name", "test-service"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				queued := sampleService(func(s *api.Service) {
					s.Status = api.DeployStatusQUEUED
				})
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &queued,
					}, nil)
				// The service never reaches the target state, so the wait
				// polls until the (virtual) deadline. The non-TTY spinner
				// dedupes repeated messages, so those polls add no stderr lines.
				m.EXPECT().GetServiceWithResponse(validCtx, testProjectID, "svc-12345").
					Return(&api.GetServiceResponse{
						HTTPResponse: httpResponse(http.StatusOK),
						JSON200:      &queued,
					}, nil).AnyTimes()
			},
			wantErr:    "wait timeout reached after 30m0s - service may still be provisioning",
			wantStdout: sampleServiceCreateQueuedTable,
			// SilenceErrors is set after the wait fails, so Cobra doesn't
			// print the usual "Error:" line.
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Default service set to svc-12345.
Waiting for service to be ready (timeout: 30m0s)...
⢎  Service status: QUEUED
Error: wait timeout reached after 30m0s - service may still be provisioning
`,
			checks: []checkFunc{checkExitCode(common.ExitTimeout)},
		},
		{
			name: "json output",
			args: []string{"service", "create", "--name", "test-service", "--no-wait", "-o", "json"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &svc,
					}, nil)
			},
			wantStdout: sampleServiceCreateJSON,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Default service set to svc-12345.
Service is being created. Use 'tiger service list' to check status.
`,
		},
		{
			name: "yaml output",
			args: []string{"service", "create", "--name", "test-service", "--no-wait", "-o", "yaml"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &svc,
					}, nil)
			},
			wantStdout: sampleServiceCreateYAML,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Default service set to svc-12345.
Service is being created. Use 'tiger service list' to check status.
`,
		},
		{
			name: "env output",
			args: []string{"service", "create", "--name", "test-service", "--no-wait", "-o", "env"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &svc,
					}, nil)
			},
			wantStdout: `PGHOST=svc-12345.project.tsdb.cloud.timescale.com
PGPORT=5432
PGDATABASE=tsdb
PGUSER=tsdbadmin
`,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Default service set to svc-12345.
Service is being created. Use 'tiger service list' to check status.
`,
		},
		{
			name: "with-password includes initial password in output",
			args: []string{"service", "create", "--name", "test-service", "--no-wait", "--with-password", "-o", "env"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				pwSvc := sampleService(func(s *api.Service) {
					s.InitialPassword = new("init-pass-123")
				})
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &pwSvc,
					}, nil)
			},
			wantStdout: `PGHOST=svc-12345.project.tsdb.cloud.timescale.com
PGPORT=5432
PGDATABASE=tsdb
PGUSER=tsdbadmin
PGPASSWORD=init-pass-123
`,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Password saved to system keyring
Default service set to svc-12345.
Service is being created. Use 'tiger service list' to check status.
`,
		},
		{
			// Without the experimental gate, no platform is sent.
			name: "all creation flags mapped to request",
			args: []string{
				"service", "create", "--name", "test-service",
				"--addons", "time-series", "--region", "eu-central-1",
				"--replicas", "2", "--cpu", "1", "--memory", "4",
				"--environment", "prod", "--no-wait", "--no-set-default", "-o", "env",
			},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, api.ServiceCreate{
					Name:           "test-service",
					Addons:         &[]api.ServiceCreateAddons{"time-series"},
					RegionCode:     new("eu-central-1"),
					ReplicaCount:   new(2),
					CPUMillis:      new("1000"),
					MemoryGbs:      new("4"),
					EnvironmentTag: new(api.EnvironmentTagPROD),
				}).Return(&api.CreateServiceResponse{
					HTTPResponse: httpResponse(http.StatusAccepted),
					JSON202:      &svc,
				}, nil)
			},
			wantStdout: `PGHOST=svc-12345.project.tsdb.cloud.timescale.com
PGPORT=5432
PGDATABASE=tsdb
PGUSER=tsdbadmin
`,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Service is being created. Use 'tiger service list' to check status.
`,
		},
		{
			name: "experimental sends the standard platform by default",
			args: []string{"service", "create", "--name", "test-service", "--no-wait", "--no-set-default", "-o", "env"},
			opts: []runOption{experimental},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				req := baseReq
				req.Platform = new(api.ServicePlatformSTANDARD)
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, req).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &svc,
					}, nil)
			},
			wantStdout: `PGHOST=svc-12345.project.tsdb.cloud.timescale.com
PGPORT=5432
PGDATABASE=tsdb
PGUSER=tsdbadmin
`,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Service is being created. Use 'tiger service list' to check status.
`,
		},
		{
			// The API validates the IOPS value, so it's sent as given.
			name: "experimental platform fluid and iops mapped to request and shown in output",
			args: []string{"service", "create", "--name", "test-service", "--platform", "fluid", "--iops", "12000", "--no-wait", "--no-set-default"},
			opts: []runOption{experimental},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				req := baseReq
				req.Platform = new(api.ServicePlatformFLUID)
				req.Iops = new(12000)
				fluidSvc := sampleService(fluidPlatform, withIOPS(12000))
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, req).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &fluidSvc,
					}, nil)
			},
			wantStdout: `┌───────────────────┬─────────────────────────────────────────────────────────────────────────────────────────────┐
│     PROPERTY      │                                            VALUE                                            │
├───────────────────┼─────────────────────────────────────────────────────────────────────────────────────────────┤
│ Service ID        │ svc-12345                                                                                   │
│ Name              │ test-service                                                                                │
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
│ Console URL       │ https://console.cloud.tigerdata.com/projects/test-project-123/services/svc-12345/overview   │
└───────────────────┴─────────────────────────────────────────────────────────────────────────────────────────────┘
`,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Service is being created. Use 'tiger service list' to check status.
`,
		},
		{
			name: "experimental fluid platform cpu only auto-configures memory",
			args: []string{"service", "create", "--name", "test-service", "--platform", "fluid", "--cpu", "1", "--no-wait", "--no-set-default", "-o", "env"},
			opts: []runOption{experimental},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				req := baseReq
				req.Platform = new(api.ServicePlatformFLUID)
				req.CPUMillis = new("1000")
				req.MemoryGbs = new("8")
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, req).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &svc,
					}, nil)
			},
			wantStdout: `PGHOST=svc-12345.project.tsdb.cloud.timescale.com
PGPORT=5432
PGDATABASE=tsdb
PGUSER=tsdbadmin
`,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Service is being created. Use 'tiger service list' to check status.
`,
		},
		{
			name: "fractional cores",
			args: []string{"service", "create", "--name", "test-service", "--cpu", "0.5", "--no-wait", "--no-set-default", "-o", "env"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				req := baseReq
				req.CPUMillis = new("500")
				req.MemoryGbs = new("2")
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, req).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &svc,
					}, nil)
			},
			wantStdout: `PGHOST=svc-12345.project.tsdb.cloud.timescale.com
PGPORT=5432
PGDATABASE=tsdb
PGUSER=tsdbadmin
`,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Service is being created. Use 'tiger service list' to check status.
`,
		},
		{
			// Millicores are deprecated but still accepted for backwards
			// compatibility.
			name: "deprecated millicores",
			args: []string{"service", "create", "--name", "test-service", "--cpu", "500", "--no-wait", "--no-set-default", "-o", "env"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				req := baseReq
				req.CPUMillis = new("500")
				req.MemoryGbs = new("2")
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, req).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &svc,
					}, nil)
			},
			wantStdout: `PGHOST=svc-12345.project.tsdb.cloud.timescale.com
PGPORT=5432
PGDATABASE=tsdb
PGUSER=tsdbadmin
`,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Service is being created. Use 'tiger service list' to check status.
`,
		},
		{
			name: "addons none sends empty list",
			args: []string{"service", "create", "--name", "test-service", "--addons", "none", "--no-wait", "--no-set-default", "-o", "env"},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, api.ServiceCreate{
					Name:           "test-service",
					Addons:         &[]api.ServiceCreateAddons{},
					ReplicaCount:   new(0),
					EnvironmentTag: new(api.EnvironmentTagDEV),
				}).Return(&api.CreateServiceResponse{
					HTTPResponse: httpResponse(http.StatusAccepted),
					JSON202:      &svc,
				}, nil)
			},
			wantStdout: `PGHOST=svc-12345.project.tsdb.cloud.timescale.com
PGPORT=5432
PGDATABASE=tsdb
PGUSER=tsdbadmin
`,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Service is being created. Use 'tiger service list' to check status.
`,
		},
		{
			name: "output flag does not persist to config file",
			args: []string{"service", "create", "--name", "test-service", "--no-wait", "-o", "json"},
			opts: []runOption{withConfig(map[string]any{"output": "yaml"})},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, baseReq).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &svc,
					}, nil)
			},
			wantStdout: sampleServiceCreateJSON,
			wantStderr: `Creating service 'test-service'...
Service ID: svc-12345
Default service set to svc-12345.
Service is being created. Use 'tiger service list' to check status.
`,
			checks: []checkFunc{func(t *testing.T, result cmdResult) {
				// setDefaultService rewrites the config file; the -o flag must
				// not leak into it.
				cfg, err := config.Load(testFlags(t, result.configDir))
				if err != nil {
					t.Fatalf("failed to load config: %v", err)
				}
				if cfg.Output != "yaml" {
					t.Errorf("config output = %q, want %q", cfg.Output, "yaml")
				}
			}},
		},
		{
			name: "auto-generated name",
			args: []string{"service", "create", "--no-wait", "--no-set-default", "-o", "env"},
			opts: []runOption{withGenerateServiceName("db-42424")},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				req := baseReq
				req.Name = "db-42424"
				m.EXPECT().CreateServiceWithResponse(validCtx, testProjectID, req).
					Return(&api.CreateServiceResponse{
						HTTPResponse: httpResponse(http.StatusAccepted),
						JSON202:      &svc,
					}, nil)
			},
			wantStdout: `PGHOST=svc-12345.project.tsdb.cloud.timescale.com
PGPORT=5432
PGDATABASE=tsdb
PGUSER=tsdbadmin
`,
			wantStderr: `Creating service 'db-42424'...
Service ID: svc-12345
Service is being created. Use 'tiger service list' to check status.
`,
		},
	})
}

// sampleServiceCreateTable is the table rendering of sampleService() as
// printed by service create.
const sampleServiceCreateTable = `┌───────────────────┬─────────────────────────────────────────────────────────────────────────────────────────────┐
│     PROPERTY      │                                            VALUE                                            │
├───────────────────┼─────────────────────────────────────────────────────────────────────────────────────────────┤
│ Service ID        │ svc-12345                                                                                   │
│ Name              │ test-service                                                                                │
│ Status            │ READY                                                                                       │
│ Type              │ TIMESCALEDB                                                                                 │
│ Region            │ us-east-1                                                                                   │
│ CPU               │ 1 core                                                                                      │
│ Memory            │ 4 GB                                                                                        │
│ Storage           │ 843.5 GB used                                                                               │
│ Created           │ 2025-01-15 10:30:00 UTC                                                                     │
│ Direct Endpoint   │ svc-12345.project.tsdb.cloud.timescale.com:5432                                             │
│ Connection String │ postgresql://tsdbadmin@svc-12345.project.tsdb.cloud.timescale.com:5432/tsdb?sslmode=require │
│ Console URL       │ https://console.cloud.tigerdata.com/projects/test-project-123/services/svc-12345/overview   │
└───────────────────┴─────────────────────────────────────────────────────────────────────────────────────────────┘
`

// sampleServiceCreateQueuedTable is the same table with a QUEUED status.
const sampleServiceCreateQueuedTable = `┌───────────────────┬─────────────────────────────────────────────────────────────────────────────────────────────┐
│     PROPERTY      │                                            VALUE                                            │
├───────────────────┼─────────────────────────────────────────────────────────────────────────────────────────────┤
│ Service ID        │ svc-12345                                                                                   │
│ Name              │ test-service                                                                                │
│ Status            │ QUEUED                                                                                      │
│ Type              │ TIMESCALEDB                                                                                 │
│ Region            │ us-east-1                                                                                   │
│ CPU               │ 1 core                                                                                      │
│ Memory            │ 4 GB                                                                                        │
│ Storage           │ 843.5 GB used                                                                               │
│ Created           │ 2025-01-15 10:30:00 UTC                                                                     │
│ Direct Endpoint   │ svc-12345.project.tsdb.cloud.timescale.com:5432                                             │
│ Connection String │ postgresql://tsdbadmin@svc-12345.project.tsdb.cloud.timescale.com:5432/tsdb?sslmode=require │
│ Console URL       │ https://console.cloud.tigerdata.com/projects/test-project-123/services/svc-12345/overview   │
└───────────────────┴─────────────────────────────────────────────────────────────────────────────────────────────┘
`

const sampleServiceCreateJSON = `{
  "created": "2025-01-15T10:30:00Z",
  "endpoint": {
    "host": "svc-12345.project.tsdb.cloud.timescale.com",
    "port": 5432
  },
  "metrics": {
    "cpu_millicores": 1200,
    "memory_mb": 3072,
    "milli_cpu": 1200,
    "storage_mb": 863744
  },
  "name": "test-service",
  "project_id": "test-project-123",
  "region_code": "us-east-1",
  "resources": [
    {
      "id": "resource-1",
      "spec": {
        "cpu_millis": 1000,
        "memory_gbs": 4
      }
    }
  ],
  "service_id": "svc-12345",
  "service_type": "TIMESCALEDB",
  "status": "READY",
  "role": "tsdbadmin",
  "host": "svc-12345.project.tsdb.cloud.timescale.com",
  "port": 5432,
  "database": "tsdb",
  "connection_string": "postgresql://tsdbadmin@svc-12345.project.tsdb.cloud.timescale.com:5432/tsdb?sslmode=require",
  "console_url": "https://console.cloud.tigerdata.com/projects/test-project-123/services/svc-12345/overview"
}
`

const sampleServiceCreateYAML = `connection_string: postgresql://tsdbadmin@svc-12345.project.tsdb.cloud.timescale.com:5432/tsdb?sslmode=require
console_url: https://console.cloud.tigerdata.com/projects/test-project-123/services/svc-12345/overview
created: "2025-01-15T10:30:00Z"
database: tsdb
endpoint:
  host: svc-12345.project.tsdb.cloud.timescale.com
  port: 5432
host: svc-12345.project.tsdb.cloud.timescale.com
metrics:
  cpu_millicores: 1200
  memory_mb: 3072
  milli_cpu: 1200
  storage_mb: 863744
name: test-service
port: 5432
project_id: test-project-123
region_code: us-east-1
resources:
  - id: resource-1
    spec:
      cpu_millis: 1000
      memory_gbs: 4
role: tsdbadmin
service_id: svc-12345
service_type: TIMESCALEDB
status: READY
`
