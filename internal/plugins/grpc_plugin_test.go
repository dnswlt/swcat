package plugins

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/dnswlt/swcat/internal/catalog"
	catalog_pb "github.com/dnswlt/swcat/internal/catalog/pb"
	plugin_pb "github.com/dnswlt/swcat/internal/plugins/pb"
	"github.com/dnswlt/swcat/internal/repo"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// fakePluginServer answers every Execute call with a fixed response.
type fakePluginServer struct {
	plugin_pb.UnimplementedPluginServiceServer
	resp *plugin_pb.ExecuteResponse
}

func (s *fakePluginServer) Execute(context.Context, *plugin_pb.ExecuteRequest) (*plugin_pb.ExecuteResponse, error) {
	return s.resp, nil
}

func testComponent() *catalog.Component {
	return &catalog.Component{
		Metadata: &catalog.Metadata{Name: "some-component"},
		Spec: &catalog.ComponentSpec{
			Type:      "service",
			Lifecycle: "production",
			Owner:     &catalog.Ref{Name: "owner"},
			System:    &catalog.Ref{Name: "system"},
		},
	}
}

// runGRPCPlugin starts an in-memory plugin server returning resp, runs a
// GRPCPlugin named "remote" against it for entity through the registry, and
// returns the result.
func runGRPCPlugin(t *testing.T, resp *plugin_pb.ExecuteResponse, entity catalog.Entity) (*RunResult, error) {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	plugin_pb.RegisterPluginServiceServer(srv, &fakePluginServer{resp: resp})
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)

	cfg, err := ParseConfig([]byte(`
plugins:
  remote:
    kind: GRPCPlugin
    trigger: "kind:Component OR kind:Group"
    spec:
      address: passthrough:///bufnet
`))
	if err != nil {
		t.Fatalf("ParseConfig failed: %v", err)
	}
	registry, err := NewRegistry(cfg, Services{})
	if err != nil {
		t.Fatalf("NewRegistry failed: %v", err)
	}
	registry.triggers["remote"].plugin.(*GRPCPlugin).dialOptions = []grpc.DialOption{
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
	}
	repository := repo.NewRepository()
	repository.AddEntity(entity)
	return registry.Run(context.Background(), repository, entity)
}

func TestGRPCPlugin_Observations(t *testing.T) {
	value, err := structpb.NewValue(map[string]any{"status": "green", "count": 3})
	if err != nil {
		t.Fatalf("NewValue failed: %v", err)
	}
	explicitTime := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	resp := &plugin_pb.ExecuteResponse{
		Success: true,
		Observations: map[string]*catalog_pb.Observation{
			// No producer or timestamp: swcat fills them in.
			"remote/health": {Value: value},
			// Both set by the plugin: kept as they are.
			"remote/build": {
				Value:     structpb.NewStringValue("v1.2.3"),
				Producer:  "build-scanner",
				UpdatedAt: timestamppb.New(explicitTime),
				Version:   "1.2.3",
				Meta:      map[string]string{"source": "ci"},
			},
		},
		RemovedObservations: []string{"swcat-lint/finding-remote"},
	}

	before := time.Now()
	result, err := runGRPCPlugin(t, resp, testComponent())
	after := time.Now()
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	health, ok := result.Observations["remote/health"]
	if !ok {
		t.Fatalf("missing observation remote/health, got %v", result.Observations)
	}
	var got map[string]any
	if err := json.Unmarshal(health.Value, &got); err != nil {
		t.Fatalf("observation value is not JSON: %v: %s", err, health.Value)
	}
	if got["status"] != "green" || got["count"] != float64(3) {
		t.Errorf("value = %s, want {\"count\":3,\"status\":\"green\"}", health.Value)
	}
	if health.Producer != "remote" {
		t.Errorf("producer = %q, want the plugin name %q", health.Producer, "remote")
	}
	if health.UpdatedAt.Before(before) || health.UpdatedAt.After(after) {
		t.Errorf("updatedAt = %v, want a time in [%v, %v]", health.UpdatedAt, before, after)
	}

	build := result.Observations["remote/build"]
	if string(build.Value) != `"v1.2.3"` {
		t.Errorf("value = %s, want %q", build.Value, `"v1.2.3"`)
	}
	if build.Producer != "build-scanner" {
		t.Errorf("producer = %q, want %q", build.Producer, "build-scanner")
	}
	if !build.UpdatedAt.Equal(explicitTime) {
		t.Errorf("updatedAt = %v, want %v", build.UpdatedAt, explicitTime)
	}
	if build.Version != "1.2.3" || build.Meta["source"] != "ci" {
		t.Errorf("version/meta = %q/%v, want 1.2.3/map[source:ci]", build.Version, build.Meta)
	}

	if len(result.RemovedObservations) != 1 || result.RemovedObservations[0] != "swcat-lint/finding-remote" {
		t.Errorf("removed = %v, want [swcat-lint/finding-remote]", result.RemovedObservations)
	}
	if len(result.Annotations) != 0 {
		t.Errorf("annotations = %v, want none", result.Annotations)
	}
}

func TestGRPCPlugin_InvalidObservations(t *testing.T) {
	tests := []struct {
		name    string
		resp    *plugin_pb.ExecuteResponse
		wantErr string
	}{
		{
			name: "invalid key",
			resp: &plugin_pb.ExecuteResponse{
				Success: true,
				Observations: map[string]*catalog_pb.Observation{
					"not a key": {Value: structpb.NewBoolValue(true)},
				},
			},
			wantErr: `invalid observation key "not a key"`,
		},
		{
			name: "missing value",
			resp: &plugin_pb.ExecuteResponse{
				Success: true,
				Observations: map[string]*catalog_pb.Observation{
					"remote/empty": {Producer: "x"},
				},
			},
			wantErr: `observation "remote/empty" without a value`,
		},
		{
			name: "empty value message",
			resp: &plugin_pb.ExecuteResponse{
				Success: true,
				Observations: map[string]*catalog_pb.Observation{
					"remote/empty": {Value: &structpb.Value{}},
				},
			},
			wantErr: `observation "remote/empty" without a value`,
		},
		{
			name: "out-of-range timestamp",
			resp: &plugin_pb.ExecuteResponse{
				Success: true,
				Observations: map[string]*catalog_pb.Observation{
					"remote/late": {
						Value:     structpb.NewBoolValue(true),
						UpdatedAt: &timestamppb.Timestamp{Seconds: 1 << 40},
					},
				},
			},
			wantErr: `observation "remote/late" with invalid updated_at`,
		},
		{
			name: "invalid removed key",
			resp: &plugin_pb.ExecuteResponse{
				Success:             true,
				RemovedObservations: []string{"no spaces allowed"},
			},
			wantErr: `invalid removed observation key "no spaces allowed"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runGRPCPlugin(t, tc.resp, testComponent())
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("err = %v, want one containing %q", err, tc.wantErr)
			}
		})
	}
}

// Groups have no status, so observations for one would be dropped. The run
// must fail instead of reporting success.
func TestGRPCPlugin_ObservationsOnGroup(t *testing.T) {
	group := &catalog.Group{
		Metadata: &catalog.Metadata{Name: "team"},
		Spec:     &catalog.GroupSpec{Type: "team", Profile: &catalog.GroupSpecProfile{}},
	}
	for _, resp := range []*plugin_pb.ExecuteResponse{
		{Success: true, Observations: map[string]*catalog_pb.Observation{
			"remote/x": {Value: structpb.NewBoolValue(true)},
		}},
		{Success: true, RemovedObservations: []string{"remote/x"}},
	} {
		_, err := runGRPCPlugin(t, resp, group)
		if err == nil || !strings.Contains(err.Error(), "Group entities cannot hold any") {
			t.Errorf("err = %v, want one saying Groups cannot hold observations", err)
		}
	}

	// A response without observations still succeeds for a Group.
	if _, err := runGRPCPlugin(t, &plugin_pb.ExecuteResponse{Success: true}, group); err != nil {
		t.Errorf("empty response for a Group: %v", err)
	}
}
