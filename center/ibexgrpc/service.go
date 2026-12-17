package ibexgrpc

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/rpc"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	n9ectx "github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ugorji/go/codec"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

const (
	serviceName          = "n9e.ibex.v1.AgentControl"
	getTaskMetaMethod    = "/n9e.ibex.v1.AgentControl/GetTaskMeta"
	configChangedChannel = "n9e:categraf:remote-config:changed"
)

type reportRequest struct {
	Ident       string
	ReportTasks []ReportTask
}
type reportResponse struct {
	Message     string
	AssignTasks []AssignTask
}

type legacyClient struct {
	client *rpc.Client
	mu     sync.Mutex
}

func dialLegacy(addr string) (*legacyClient, error) {
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("dial local IBEX bridge %s: %w", addr, err)
	}
	bufConn := struct {
		io.Closer
		*bufio.Reader
		*bufio.Writer
	}{conn, bufio.NewReader(conn), bufio.NewWriter(conn)}
	var mh codec.MsgpackHandle
	mh.MapType = reflect.TypeOf(map[string]interface{}(nil))
	return &legacyClient{client: rpc.NewClientWithCodec(codec.MsgpackSpecRpc.ClientCodec(bufConn, &mh))}, nil
}

func (c *legacyClient) call(method string, args, reply interface{}) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.client.Call(method, args, reply)
}

func (c *legacyClient) close() {
	if c != nil && c.client != nil {
		_ = c.client.Close()
	}
}

type configVersionEntry struct {
	Plugin   string `json:"plugin"`
	Checksum string `json:"checksum"`
}

type configVersionPayload struct {
	Configs         []configVersionEntry `json:"configs"`
	DisabledPlugins []string             `json:"disabled_plugins"`
}

type session struct {
	agentID        string
	ident          string
	credential     string
	token          string // legacy source_token fallback
	notify         chan struct{}
	closeCh        chan struct{}
	closeOnce      sync.Once
	lastVersion    string // last snapshot sent by the server
	appliedVersion string // last version acknowledged by the agent
	lastAuthAt     int64
	taskMu         sync.RWMutex
	assignedTasks  map[int64]struct{}
}

func (sess *session) stop() {
	sess.closeOnce.Do(func() {
		if sess.closeCh != nil {
			close(sess.closeCh)
		}
	})
}

func (sess *session) allowTask(taskID int64) {
	if taskID <= 0 {
		return
	}
	sess.taskMu.Lock()
	sess.assignedTasks[taskID] = struct{}{}
	sess.taskMu.Unlock()
}

func (sess *session) finishTask(taskID int64) {
	sess.taskMu.Lock()
	delete(sess.assignedTasks, taskID)
	sess.taskMu.Unlock()
}

func (sess *session) mayReadTask(taskID int64) bool {
	sess.taskMu.RLock()
	_, ok := sess.assignedTasks[taskID]
	sess.taskMu.RUnlock()
	return ok
}

type service struct {
	appCtx *n9ectx.Context
	bridge string
	mu     sync.RWMutex
	// One active control stream per ident. A newer authenticated connection
	// closes the previous stream; unregister checks pointer identity so an old
	// stream cannot remove the replacement session.
	sessions map[string]*session
}

func (s *service) notifyAll() {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, sess := range s.sessions {
		select {
		case sess.notify <- struct{}{}:
		default:
		}
	}
}

func (s *service) register(sess *session) {
	s.mu.Lock()
	old := s.sessions[sess.ident]
	s.sessions[sess.ident] = sess
	if old != nil && old != sess {
		old.stop()
	}
	s.mu.Unlock()
}

func (s *service) unregister(sess *session) {
	s.mu.Lock()
	if current := s.sessions[sess.ident]; current == sess {
		delete(s.sessions, sess.ident)
	}
	s.mu.Unlock()
}

func (s *service) closeIdent(ident string) {
	s.mu.RLock()
	sess := s.sessions[strings.TrimSpace(ident)]
	s.mu.RUnlock()
	if sess != nil {
		sess.stop()
	}
}

func tokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *service) authenticate(agentID, ident, credential, legacyToken, scope string) error {
	agentID = strings.TrimSpace(agentID)
	ident = strings.TrimSpace(ident)
	credential = strings.TrimSpace(credential)
	legacyToken = strings.TrimSpace(legacyToken)
	if ident == "" || len(ident) > 191 {
		return status.Error(codes.Unauthenticated, "agent ident is required")
	}
	// New enrollment identity. AgentID + credential is preferred; legacy
	// SourceToken remains available only for explicitly migrated old agents.
	if agentID != "" && credential != "" {
		if !s.appCtx.IsCenter {
			if err := s.authorizeFromCenter(agentID, ident, credential, scope); err != nil {
				if status.Code(err) == codes.Unavailable {
					return err
				}
				return status.Errorf(codes.Unauthenticated, "validate agent credential through center: %v", err)
			}
			return nil
		}
		if _, err := models.CategrafAgentAuthenticate(s.appCtx, agentID, ident, credential, scope); err != nil {
			if models.IsSQLiteBusyError(err) {
				return status.Error(codes.Unavailable, "agent registry database is busy; retry authentication")
			}
			if models.IsCategrafAgentAuthError(err) {
				return status.Errorf(codes.Unauthenticated, "agent credential rejected: %v", err)
			}
			return status.Errorf(codes.Internal, "agent credential validation failed: %v", err)
		}
		return nil
	}
	// Legacy token path is retained for a rolling migration. It must not be
	// used by newly enrolled agents.
	if legacyToken == "" {
		return status.Error(codes.Unauthenticated, "agent credential is required")
	}
	if !s.appCtx.IsCenter {
		if _, err := s.snapshotFromCenter("", ident, legacyToken); err != nil {
			return status.Errorf(codes.Unauthenticated, "validate legacy agent token through center: %v", err)
		}
		return nil
	}
	row, err := models.GetSourceTokenBySource(s.appCtx, models.SourceTypeCategrafAgent, ident, tokenDigest(legacyToken))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return status.Error(codes.Unauthenticated, "invalid legacy agent token")
		}
		return status.Errorf(codes.Internal, "validate legacy agent token: %v", err)
	}
	if row == nil || row.IsExpired() {
		return status.Error(codes.Unauthenticated, "legacy agent token expired")
	}
	return nil
}

func (s *service) authorizeFromCenter(agentID, ident, credential, scope string) error {
	if len(s.appCtx.CenterApi.Addrs) == 0 {
		return fmt.Errorf("center API address is not configured")
	}
	timeout := 5 * time.Second
	if s.appCtx.CenterApi.Timeout > 0 {
		timeout = time.Duration(s.appCtx.CenterApi.Timeout) * time.Millisecond
	}
	client := &http.Client{Timeout: timeout}
	var lastErr error
	for _, addr := range s.appCtx.CenterApi.Addrs {
		endpoint := strings.TrimRight(strings.TrimSpace(addr), "/") + "/v1/n9e/center/agent/authorize"
		body, _ := json.Marshal(map[string]string{"agent_id": agentID, "ident": ident, "credential": credential, "scope": scope})
		req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(string(body)))
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		if s.appCtx.CenterApi.InternalToken != "" {
			req.Header.Set("X-N9E-Internal-Token", s.appCtx.CenterApi.InternalToken)
		}
		if s.appCtx.CenterApi.BasicAuthUser != "" {
			req.SetBasicAuth(s.appCtx.CenterApi.BasicAuthUser, s.appCtx.CenterApi.BasicAuthPass)
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			if resp.StatusCode >= http.StatusInternalServerError {
				lastErr = status.Errorf(codes.Unavailable, "center returned HTTP %d", resp.StatusCode)
			} else {
				lastErr = fmt.Errorf("center returned HTTP %d", resp.StatusCode)
			}
			continue
		}
		var envelope struct {
			Dat   map[string]interface{} `json:"dat"`
			Error interface{}            `json:"error"`
		}
		decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&envelope)
		resp.Body.Close()
		if decodeErr != nil {
			lastErr = decodeErr
			continue
		}
		if envelope.Dat["status"] != models.CategrafAgentActive {
			return fmt.Errorf("agent is not active")
		}
		return nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no valid center API address")
	}
	return lastErr
}

func (s *service) snapshot(agentID, ident, credential, legacyToken string) (ServerResponse, error) {
	if !s.appCtx.IsCenter {
		return s.snapshotFromCenter(agentID, ident, credentialOrLegacy(credential, legacyToken))
	}
	target, err := models.TargetGetByIdent(s.appCtx, ident)
	if err != nil {
		return ServerResponse{}, err
	}
	if target == nil {
		return buildSnapshot(nil), nil
	}
	groupIDs, err := models.TargetGroupIdsGetByIdent(s.appCtx, ident)
	if err != nil {
		return ServerResponse{}, err
	}
	records, err := models.CategrafRemoteConfigGetsForHostWithDisabled(s.appCtx, ident, groupIDs)
	if err != nil {
		return ServerResponse{}, err
	}
	return buildSnapshot(records), nil
}

func credentialOrLegacy(credential, legacy string) string {
	if credential != "" {
		return credential
	}
	return legacy
}

type centerProviderConfig struct {
	Config string `json:"config"`
	Format string `json:"format"`
}
type centerProviderResponse struct {
	Version         string                                     `json:"version"`
	Configs         map[string]map[string]centerProviderConfig `json:"configs"`
	DisabledPlugins []string                                   `json:"disabled_plugins"`
}

// snapshotFromCenter is used by Edge/Alert nodes, which do not own the center
// SQL database. The center endpoint validates the host-bound token and returns
// the same effective snapshot used by the center gRPC service.
func (s *service) snapshotFromCenter(agentID, ident, token string) (ServerResponse, error) {
	if len(s.appCtx.CenterApi.Addrs) == 0 {
		return ServerResponse{}, fmt.Errorf("center API address is not configured")
	}
	timeout := 5 * time.Second
	if s.appCtx.CenterApi.Timeout > 0 {
		timeout = time.Duration(s.appCtx.CenterApi.Timeout) * time.Millisecond
	}
	client := &http.Client{Timeout: timeout}
	var lastErr error
	for _, addr := range s.appCtx.CenterApi.Addrs {
		base := strings.TrimRight(strings.TrimSpace(addr), "/")
		if base == "" {
			continue
		}
		u := base + "/v1/n9e/categraf/configs?agent_hostname=" + url.QueryEscape(ident)
		if agentID != "" {
			u += "&agent_id=" + url.QueryEscape(agentID)
		}
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("X-N9E-Agent-Token", token)
		if s.appCtx.CenterApi.InternalToken != "" {
			req.Header.Set("X-N9E-Internal-Token", s.appCtx.CenterApi.InternalToken)
		}
		if s.appCtx.CenterApi.BasicAuthUser != "" {
			req.SetBasicAuth(s.appCtx.CenterApi.BasicAuthUser, s.appCtx.CenterApi.BasicAuthPass)
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("center returned HTTP %d", resp.StatusCode)
			continue
		}
		var payload centerProviderResponse
		decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 16*1024*1024)).Decode(&payload)
		resp.Body.Close()
		if decodeErr != nil {
			lastErr = decodeErr
			continue
		}
		configs := make([]RemoteConfig, 0)
		for plugin, entries := range payload.Configs {
			for checksum, item := range entries {
				configs = append(configs, RemoteConfig{Plugin: plugin, Checksum: checksum, Format: item.Format, Content: item.Config})
			}
		}
		return ServerResponse{Type: "config_snapshot", ConfigVersion: payload.Version, FullSync: true, Configs: configs, DisabledPlugins: payload.DisabledPlugins}, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no valid center API address")
	}
	return ServerResponse{}, lastErr
}

func buildSnapshot(records []models.CategrafRemoteConfig) ServerResponse {
	configs := make([]RemoteConfig, 0, len(records))
	entries := make([]configVersionEntry, 0, len(records))
	seen := make(map[string]struct{}, len(records))
	activePlugins := make(map[string]struct{})
	disabledPluginsSet := make(map[string]struct{})
	for _, item := range records {
		plugin := strings.ToLower(strings.TrimSpace(item.Plugin))
		if plugin == "" {
			continue
		}
		if item.Disabled {
			disabledPluginsSet[plugin] = struct{}{}
			continue
		}
		format := strings.ToLower(strings.TrimSpace(item.Format))
		if strings.TrimSpace(item.Content) == "" {
			continue
		}
		sum := sha256.Sum256([]byte(format + "\x00" + item.Content))
		checksum := hex.EncodeToString(sum[:])
		key := plugin + "\x00" + checksum
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		activePlugins[plugin] = struct{}{}
		configs = append(configs, RemoteConfig{Plugin: plugin, Checksum: checksum, Format: format, Content: item.Content})
		entries = append(entries, configVersionEntry{Plugin: plugin, Checksum: checksum})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Plugin == entries[j].Plugin {
			return entries[i].Checksum < entries[j].Checksum
		}
		return entries[i].Plugin < entries[j].Plugin
	})
	// A plugin is active when at least one matching record is enabled. Only
	// send an explicit tombstone when all matching records are disabled.
	disabledPlugins := make([]string, 0, len(disabledPluginsSet))
	for plugin := range disabledPluginsSet {
		if _, active := activePlugins[plugin]; !active {
			disabledPlugins = append(disabledPlugins, plugin)
		}
	}
	sort.Strings(disabledPlugins)
	sort.Slice(configs, func(i, j int) bool {
		if configs[i].Plugin == configs[j].Plugin {
			return configs[i].Checksum < configs[j].Checksum
		}
		return configs[i].Plugin < configs[j].Plugin
	})
	versionBytes, _ := json.Marshal(configVersionPayload{Configs: entries, DisabledPlugins: disabledPlugins})
	versionSum := sha256.Sum256(versionBytes)
	return ServerResponse{
		Type: "config_snapshot", ConfigVersion: hex.EncodeToString(versionSum[:]),
		FullSync: true, Configs: configs, DisabledPlugins: disabledPlugins,
	}
}

func (s *service) sendSnapshot(stream grpc.ServerStream, sess *session, force bool) error {
	if err := s.authenticate(sess.agentID, sess.ident, sess.credential, sess.token, "config"); err != nil {
		return err
	}
	snapshot, err := s.snapshot(sess.agentID, sess.ident, sess.credential, sess.token)
	if err != nil {
		return status.Errorf(codes.Internal, "build config snapshot: %v", err)
	}
	if !force && snapshot.ConfigVersion == sess.lastVersion {
		return nil
	}
	if err := stream.SendMsg(&snapshot); err != nil {
		return err
	}
	sess.lastVersion = snapshot.ConfigVersion
	return nil
}

func (s *service) Connect(stream grpc.ServerStream) error {
	var hello AgentRequest
	if err := stream.RecvMsg(&hello); err != nil {
		return err
	}
	if hello.Type != "hello" {
		return status.Error(codes.InvalidArgument, "first stream message must be hello")
	}
	if err := s.authenticate(hello.AgentID, hello.Ident, hello.Credential, hello.Token, "grpc"); err != nil {
		return err
	}

	legacy, err := dialLegacy(s.bridge)
	if err != nil {
		return status.Errorf(codes.Unavailable, "IBEX task bridge unavailable: %v", err)
	}
	defer legacy.close()

	sess := &session{agentID: hello.AgentID, ident: hello.Ident, credential: hello.Credential, token: hello.Token, notify: make(chan struct{}, 1), closeCh: make(chan struct{}), lastAuthAt: time.Now().Unix(), assignedTasks: make(map[int64]struct{})}
	s.register(sess)
	defer s.unregister(sess)

	// Always send an initial full snapshot, including an empty snapshot. An
	// empty full snapshot revokes stale configs on the agent after a disable.
	if err := s.sendSnapshot(stream, sess, true); err != nil {
		return err
	}

	recvCh := make(chan *AgentRequest, 8)
	recvErr := make(chan error, 1)
	go func() {
		for {
			req := new(AgentRequest)
			if err := stream.RecvMsg(req); err != nil {
				select {
				case recvErr <- err:
				case <-stream.Context().Done():
				}
				return
			}
			select {
			case recvCh <- req:
			case <-stream.Context().Done():
				return
			}
		}
	}()

	// Periodic reconciliation is a safety net for changes in target/group
	// membership that do not originate from the remote-config CRUD endpoints.
	reconcile := time.NewTicker(30 * time.Second)
	defer reconcile.Stop()
	for {
		select {
		case <-stream.Context().Done():
			return stream.Context().Err()
		case <-sess.closeCh:
			return status.Error(codes.Aborted, "a newer Categraf session for this ident was connected")
		case err := <-recvErr:
			return err
		case <-sess.notify:
			if err := s.sendSnapshot(stream, sess, false); err != nil {
				return err
			}
		case <-reconcile.C:
			if err := s.sendSnapshot(stream, sess, false); err != nil {
				return err
			}
		case req := <-recvCh:
			switch req.Type {
			case "heartbeat":
				// Revalidate periodically rather than on every 1s heartbeat.
				// This bounds revocation latency while avoiding a database write
				// for every Agent heartbeat.
				now := time.Now().Unix()
				if now-sess.lastAuthAt >= 30 {
					if err := s.authenticate(sess.agentID, sess.ident, sess.credential, sess.token, "grpc"); err != nil {
						return err
					}
					sess.lastAuthAt = now
				}
				var resp reportResponse
				legacyReq := reportRequest{Ident: sess.ident, ReportTasks: req.ReportTasks}
				if err := legacy.call("Server.Report", legacyReq, &resp); err != nil {
					return status.Errorf(codes.Unavailable, "legacy IBEX Report: %v", err)
				}
				// Bind task metadata access to IDs actually assigned to this Agent
				// on this authenticated control session. This prevents a valid Agent
				// credential from fetching another host's task by guessing TaskID.
				for _, task := range resp.AssignTasks {
					sess.allowTask(task.Id)
				}
				for _, reported := range req.ReportTasks {
					if reported.Status == "success" || reported.Status == "failed" {
						sess.finishTask(reported.Id)
					}
				}
				out := ServerResponse{Type: "heartbeat_response", Message: resp.Message, AssignTasks: resp.AssignTasks}
				if err := stream.SendMsg(&out); err != nil {
					return err
				}
				// If the agent reports an older/empty version, immediately resend a
				// full snapshot instead of waiting for the 30s reconciliation tick.
				if req.ConfigVersion != sess.lastVersion {
					sess.lastVersion = ""
					if err := s.sendSnapshot(stream, sess, true); err != nil {
						return err
					}
				}
			case "config_ack":
				if req.AckSuccess {
					sess.appliedVersion = req.AppliedVersion
					log.Printf("I! categraf gRPC config applied ident=%s version=%s", sess.ident, req.AppliedVersion)
				} else {
					log.Printf("W! categraf gRPC config apply failed ident=%s version=%s error=%s", sess.ident, req.AppliedVersion, req.AckError)
					// Force the next reconciliation to resend the current snapshot.
					sess.lastVersion = ""
					select {
					case sess.notify <- struct{}{}:
					default:
					}
				}
			default:
				log.Printf("W! ignore unknown Categraf gRPC request type=%q ident=%s", req.Type, sess.ident)
			}
		}
	}
}

func (s *service) GetTaskMeta(ctx context.Context, req *TaskMetaRequest) (*TaskMetaResponse, error) {
	if err := s.authenticate(req.AgentID, req.Ident, req.Credential, req.Token, "task_report"); err != nil {
		return nil, err
	}
	if req.AgentID != "" {
		s.mu.RLock()
		sess := s.sessions[strings.TrimSpace(req.Ident)]
		s.mu.RUnlock()
		if sess == nil || sess.agentID != req.AgentID || !sess.mayReadTask(req.TaskID) {
			return nil, status.Error(codes.PermissionDenied, "task is not assigned to this Agent session")
		}
	}
	legacy, err := dialLegacy(s.bridge)
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "IBEX task bridge unavailable: %v", err)
	}
	defer legacy.close()
	var response TaskMetaResponse
	if err := legacy.call("Server.GetTaskMeta", req.TaskID, &response); err != nil {
		return nil, status.Errorf(codes.Unavailable, "legacy IBEX GetTaskMeta: %v", err)
	}
	return &response, nil
}

type agentControlServer interface {
	Connect(grpc.ServerStream) error
	GetTaskMeta(context.Context, *TaskMetaRequest) (*TaskMetaResponse, error)
}

func registerService(g *grpc.Server, srv *service) {
	g.RegisterService(&grpc.ServiceDesc{
		ServiceName: serviceName,
		HandlerType: (*agentControlServer)(nil),
		Methods:     []grpc.MethodDesc{{MethodName: "GetTaskMeta", Handler: getTaskMetaHandler}},
		Streams:     []grpc.StreamDesc{{StreamName: "Connect", Handler: connectHandler, ServerStreams: true, ClientStreams: true}},
	}, srv)
}

func connectHandler(srv interface{}, stream grpc.ServerStream) error {
	return srv.(agentControlServer).Connect(stream)
}

func getTaskMetaHandler(srv interface{}, ctx context.Context, dec func(interface{}) error, interceptor grpc.UnaryServerInterceptor) (interface{}, error) {
	in := new(TaskMetaRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(agentControlServer).GetTaskMeta(ctx, in)
	}
	info := &grpc.UnaryServerInfo{Server: srv, FullMethod: getTaskMetaMethod}
	handler := func(ctx context.Context, req interface{}) (interface{}, error) {
		return srv.(agentControlServer).GetTaskMeta(ctx, req.(*TaskMetaRequest))
	}
	return interceptor(ctx, in, info, handler)
}
