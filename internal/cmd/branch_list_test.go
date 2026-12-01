package cmd

import (
	"errors"
	"net/http"
	"testing"

	"github.com/timescale/tiger-cli/internal/api"
	"github.com/timescale/tiger-cli/internal/api/mocks"
	"github.com/timescale/tiger-cli/internal/common"
)

func TestBranchListCmd(t *testing.T) {
	paused := sampleBranch(func(b *api.Branch) {
		b.ID = "br-67890"
		b.Name = "feature/user-auth"
		b.Status = api.DeployStatusPAUSED
	})
	expectList := func(branches ...api.Branch) func(m *mocks.MockClientWithResponsesInterface) {
		return func(m *mocks.MockClientWithResponsesInterface) {
			expectResolveRef(m, "svc-12345", sampleService())
			m.EXPECT().GetBranchesWithResponse(validCtx, testProjectID, "svc-12345", nil).
				Return(&api.GetBranchesResponse{
					HTTPResponse: httpResponse(http.StatusOK),
					JSON200:      &branches,
				}, nil)
		}
	}

	runCmdTests(t, []cmdTest{
		{
			name:    "not logged in",
			args:    []string{"branch", "list", "svc-12345"},
			opts:    []runOption{withExperimental(), withNotLoggedIn()},
			wantErr: notLoggedInMsg,
			checks:  []checkFunc{checkExitCode(common.ExitAuthenticationError)},
		},
		{
			name:    "missing service id",
			args:    []string{"branch", "list"},
			opts:    []runOption{withExperimental()},
			wantErr: "service name or ID is required. Provide it as an argument or set a default with 'tiger config set service_id <service-id>'",
		},
		{
			name: "service not found",
			args: []string{"branch", "list", "svc-12345"},
			opts: []runOption{withExperimental()},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRefNotFound(m, "svc-12345")
			},
			wantErr: "service 'svc-12345' not found",
			checks:  []checkFunc{checkExitCode(common.ExitServiceNotFound)},
		},
		{
			name: "network error",
			args: []string{"branch", "list", "svc-12345"},
			opts: []runOption{withExperimental()},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRefID(m, "svc-12345")
				m.EXPECT().GetBranchesWithResponse(validCtx, testProjectID, "svc-12345", nil).
					Return(nil, errors.New("connection refused"))
			},
			wantErr: "failed to list branches: connection refused",
		},
		{
			name: "API error",
			args: []string{"branch", "list", "svc-12345"},
			opts: []runOption{withExperimental()},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRefID(m, "svc-12345")
				m.EXPECT().GetBranchesWithResponse(validCtx, testProjectID, "svc-12345", nil).
					Return(&api.GetBranchesResponse{
						HTTPResponse: httpResponse(http.StatusForbidden),
						JSON4XX:      &api.Error{Message: new("forbidden")},
					}, nil)
			},
			wantErr: "forbidden",
			checks:  []checkFunc{checkExitCode(common.ExitPermissionDenied)},
		},
		{
			name: "nil response body",
			args: []string{"branch", "list", "svc-12345"},
			opts: []runOption{withExperimental()},
			mock: func(m *mocks.MockClientWithResponsesInterface) {
				expectResolveRefID(m, "svc-12345")
				m.EXPECT().GetBranchesWithResponse(validCtx, testProjectID, "svc-12345", nil).
					Return(&api.GetBranchesResponse{HTTPResponse: httpResponse(http.StatusOK)}, nil)
			},
			wantErr: "empty response from API",
		},
		{
			name: "table",
			args: []string{"branch", "list", "svc-12345"},
			opts: []runOption{withExperimental()},
			mock: expectList(sampleBranch(), paused),
			wantStdout: `┌───────────┬───────────────────┬────────┬──────────────────────┬──────────────────┐
│ BRANCH ID │       NAME        │ STATUS │      CREATED BY      │     CREATED      │
├───────────┼───────────────────┼────────┼──────────────────────┼──────────────────┤
│ br-12345  │ test-branch       │ READY  │ jane.doe@example.com │ 2025-01-16 09:00 │
│ br-67890  │ feature/user-auth │ PAUSED │ jane.doe@example.com │ 2025-01-16 09:00 │
└───────────┴───────────────────┴────────┴──────────────────────┴──────────────────┘
`,
		},
		{
			name: "default service from config",
			args: []string{"branch", "list"},
			opts: []runOption{withExperimental(), withConfig(map[string]any{"service_id": "svc-12345"})},
			mock: expectList(sampleBranch()),
			wantStdout: `┌───────────┬─────────────┬────────┬──────────────────────┬──────────────────┐
│ BRANCH ID │    NAME     │ STATUS │      CREATED BY      │     CREATED      │
├───────────┼─────────────┼────────┼──────────────────────┼──────────────────┤
│ br-12345  │ test-branch │ READY  │ jane.doe@example.com │ 2025-01-16 09:00 │
└───────────┴─────────────┴────────┴──────────────────────┴──────────────────┘
`,
		},
		{
			name:       "no branches",
			args:       []string{"branch", "list", "svc-12345"},
			opts:       []runOption{withExperimental()},
			mock:       expectList(),
			wantStderr: "No branches found for service 'test-service' (svc-12345).\n",
		},
		{
			// The API leaves the creator out when the user is no longer known,
			// e.g. after being deleted.
			name: "table without a creator",
			args: []string{"branch", "list", "svc-12345"},
			opts: []runOption{withExperimental()},
			mock: expectList(sampleBranch(noCreator)),
			wantStdout: `┌───────────┬─────────────┬────────┬────────────┬──────────────────┐
│ BRANCH ID │    NAME     │ STATUS │ CREATED BY │     CREATED      │
├───────────┼─────────────┼────────┼────────────┼──────────────────┤
│ br-12345  │ test-branch │ READY  │            │ 2025-01-16 09:00 │
└───────────┴─────────────┴────────┴────────────┴──────────────────┘
`,
		},
		{
			name: "json",
			args: []string{"branch", "list", "svc-12345", "-o", "json"},
			opts: []runOption{withExperimental()},
			mock: expectList(sampleBranch()),
			wantStdout: `[
  {
    "cpu_millicores": 250,
    "cpu_millis": 250,
    "created": "2025-01-16T09:00:00Z",
    "creator": {
      "email": "jane.doe@example.com",
      "id": "42",
      "name": "Jane Doe"
    },
    "endpoint": {
      "host": "br-12345.test-project-123.branch.tsdb.cloud.timescale.com",
      "port": 36956
    },
    "id": "br-12345",
    "memory_gb": 2,
    "memory_gbs": 2,
    "metrics": {
      "cpu_millicores": 120,
      "memory_mb": 512,
      "storage_mb": 1229
    },
    "name": "test-branch",
    "project_id": "test-project-123",
    "service_id": "svc-12345",
    "status": "READY",
    "service_name": "test-service",
    "role": "tsdbadmin",
    "host": "br-12345.test-project-123.branch.tsdb.cloud.timescale.com",
    "port": 36956,
    "database": "tsdb",
    "connection_string": "postgresql://tsdbadmin@br-12345.test-project-123.branch.tsdb.cloud.timescale.com:36956/tsdb?sslmode=require",
    "console_url": "https://console.cloud.tigerdata.com/projects/test-project-123/services/svc-12345/branches/br-12345/overview"
  }
]
`,
		},
		{
			// Structured output is always structured, so an empty list is
			// still a list rather than a message.
			name:       "no branches json",
			args:       []string{"branch", "list", "svc-12345", "-o", "json"},
			opts:       []runOption{withExperimental()},
			mock:       expectList(),
			wantStdout: "[]\n",
		},
		{
			// The API leaves the creator out when the user is no longer known,
			// e.g. after being deleted.
			name: "json without a creator",
			args: []string{"branch", "list", "svc-12345", "-o", "json"},
			opts: []runOption{withExperimental()},
			mock: expectList(sampleBranch(noCreator)),
			wantStdout: `[
  {
    "cpu_millicores": 250,
    "cpu_millis": 250,
    "created": "2025-01-16T09:00:00Z",
    "endpoint": {
      "host": "br-12345.test-project-123.branch.tsdb.cloud.timescale.com",
      "port": 36956
    },
    "id": "br-12345",
    "memory_gb": 2,
    "memory_gbs": 2,
    "metrics": {
      "cpu_millicores": 120,
      "memory_mb": 512,
      "storage_mb": 1229
    },
    "name": "test-branch",
    "project_id": "test-project-123",
    "service_id": "svc-12345",
    "status": "READY",
    "service_name": "test-service",
    "role": "tsdbadmin",
    "host": "br-12345.test-project-123.branch.tsdb.cloud.timescale.com",
    "port": 36956,
    "database": "tsdb",
    "connection_string": "postgresql://tsdbadmin@br-12345.test-project-123.branch.tsdb.cloud.timescale.com:36956/tsdb?sslmode=require",
    "console_url": "https://console.cloud.tigerdata.com/projects/test-project-123/services/svc-12345/branches/br-12345/overview"
  }
]
`,
		},
		{
			name: "yaml",
			args: []string{"branch", "list", "svc-12345", "-o", "yaml"},
			opts: []runOption{withExperimental()},
			mock: expectList(sampleBranch()),
			wantStdout: `- connection_string: postgresql://tsdbadmin@br-12345.test-project-123.branch.tsdb.cloud.timescale.com:36956/tsdb?sslmode=require
  console_url: https://console.cloud.tigerdata.com/projects/test-project-123/services/svc-12345/branches/br-12345/overview
  cpu_millicores: 250
  cpu_millis: 250
  created: "2025-01-16T09:00:00Z"
  creator:
    email: jane.doe@example.com
    id: "42"
    name: Jane Doe
  database: tsdb
  endpoint:
    host: br-12345.test-project-123.branch.tsdb.cloud.timescale.com
    port: 36956
  host: br-12345.test-project-123.branch.tsdb.cloud.timescale.com
  id: br-12345
  memory_gb: 2
  memory_gbs: 2
  metrics:
    cpu_millicores: 120
    memory_mb: 512
    storage_mb: 1229
  name: test-branch
  port: 36956
  project_id: test-project-123
  role: tsdbadmin
  service_id: svc-12345
  service_name: test-service
  status: READY
`,
		},
		{
			name:       "no branches yaml",
			args:       []string{"branch", "list", "svc-12345", "-o", "yaml"},
			opts:       []runOption{withExperimental()},
			mock:       expectList(),
			wantStdout: "[]\n",
		},
		{
			name: "yaml without a creator",
			args: []string{"branch", "list", "svc-12345", "-o", "yaml"},
			opts: []runOption{withExperimental()},
			mock: expectList(sampleBranch(noCreator)),
			wantStdout: `- connection_string: postgresql://tsdbadmin@br-12345.test-project-123.branch.tsdb.cloud.timescale.com:36956/tsdb?sslmode=require
  console_url: https://console.cloud.tigerdata.com/projects/test-project-123/services/svc-12345/branches/br-12345/overview
  cpu_millicores: 250
  cpu_millis: 250
  created: "2025-01-16T09:00:00Z"
  database: tsdb
  endpoint:
    host: br-12345.test-project-123.branch.tsdb.cloud.timescale.com
    port: 36956
  host: br-12345.test-project-123.branch.tsdb.cloud.timescale.com
  id: br-12345
  memory_gb: 2
  memory_gbs: 2
  metrics:
    cpu_millicores: 120
    memory_mb: 512
    storage_mb: 1229
  name: test-branch
  port: 36956
  project_id: test-project-123
  role: tsdbadmin
  service_id: svc-12345
  service_name: test-service
  status: READY
`,
		},
	})
}
