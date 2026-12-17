package ibexgrpc

import (
	"context"
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/storage"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

// ResolveAddresses returns the public gRPC listener and loopback-only legacy
// IBEX bridge listener. Empty GRPCListen reuses the historical RPCListen port.
func ResolveAddresses(rpcListen, grpcListen, bridgeListen string) (string, string, error) {
	if grpcListen == "" {
		grpcListen = rpcListen
	}
	if bridgeListen == "" {
		bridgeListen = "127.0.0.1:20091"
	}
	if grpcListen == "" {
		return "", "", fmt.Errorf("GRPCListen or RPCListen is required when UseGRPC=true")
	}
	bridgeHost, bridgePort, err := net.SplitHostPort(bridgeListen)
	if err != nil {
		return "", "", fmt.Errorf("invalid GRPCBridgeListen %q: %w", bridgeListen, err)
	}
	ip := net.ParseIP(bridgeHost)
	if bridgeHost != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", "", fmt.Errorf("GRPCBridgeListen must bind loopback only, got %q", bridgeListen)
	}
	_, grpcPort, err := net.SplitHostPort(grpcListen)
	if err != nil {
		return "", "", fmt.Errorf("invalid GRPCListen %q: %w", grpcListen, err)
	}
	if grpcPort == bridgePort {
		return "", "", fmt.Errorf("GRPCBridgeListen port must differ from GRPCListen port (%s)", grpcPort)
	}
	return grpcListen, bridgeListen, nil
}

type Config struct {
	Listen       string
	BridgeListen string
	UseTLS       bool
	CertFile     string
	KeyFile      string
}

var (
	activeBusMu sync.RWMutex
	activeBus   storage.PubsubBus
)

// NotifyConfigsChanged publishes a cross-replica invalidation event. Connected
// agents receive a complete, host-specific snapshot on their existing stream.
func publishControlEvent(payload string) {
	activeBusMu.RLock()
	bus := activeBus
	activeBusMu.RUnlock()
	if bus == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = bus.Publish(ctx, configChangedChannel, payload)
}

func NotifyConfigsChanged() { publishControlEvent("changed") }

// NotifyAgentRetired closes the active gRPC control stream for an Agent on
// every Center/Edge replica. The credential is also revoked in SQL; the Pub/Sub
// event makes the live session stop immediately instead of waiting for the
// periodic 30-second reauthentication.
func NotifyAgentRetired(ident string) {
	ident = strings.TrimSpace(ident)
	if ident == "" {
		return
	}
	publishControlEvent("retire:" + ident)
}

func Start(config Config, appCtx *ctx.Context, redis storage.Redis) (func(), error) {
	if config.Listen == "" {
		return nil, fmt.Errorf("gRPC listen address is required")
	}
	if config.BridgeListen == "" {
		return nil, fmt.Errorf("IBEX bridge listen address is required")
	}
	if appCtx == nil {
		return nil, fmt.Errorf("application context is required")
	}
	if !appCtx.IsCenter && len(appCtx.CenterApi.Addrs) == 0 {
		return nil, fmt.Errorf("CenterApi.Addrs is required for gRPC mode on Edge/Alert nodes")
	}
	listener, err := net.Listen("tcp", config.Listen)
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", config.Listen, err)
	}

	service := &service{
		appCtx:   appCtx,
		bridge:   config.BridgeListen,
		sessions: make(map[string]*session),
	}
	options := []grpc.ServerOption{
		grpc.ForceServerCodec(jsonCodec{}),
		grpc.MaxRecvMsgSize(16 * 1024 * 1024),
		grpc.MaxSendMsgSize(16 * 1024 * 1024),
	}
	if config.UseTLS {
		if config.CertFile == "" || config.KeyFile == "" {
			_ = listener.Close()
			return nil, fmt.Errorf("GRPCCert and GRPCKey are required when GRPCUseTLS=true")
		}
		cert, err := tls.LoadX509KeyPair(config.CertFile, config.KeyFile)
		if err != nil {
			_ = listener.Close()
			return nil, fmt.Errorf("load gRPC TLS key pair: %w", err)
		}
		options = append(options, grpc.Creds(credentials.NewTLS(&tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{cert},
		})))
	}
	grpcServer := grpc.NewServer(options...)
	registerService(grpcServer, service)

	bus := storage.NewPubsubBus(redis)
	activeBusMu.Lock()
	activeBus = bus
	activeBusMu.Unlock()

	ctxCancel, cancel := context.WithCancel(context.Background())
	pubsub := bus.Subscribe(ctxCancel, configChangedChannel)
	pubsubMessages := pubsub.Channel()
	go func() {
		defer pubsub.Close()
		for {
			select {
			case <-ctxCancel.Done():
				return
			case msg, ok := <-pubsubMessages:
				if !ok {
					return
				}
				if strings.HasPrefix(msg.Payload, "retire:") {
					service.closeIdent(strings.TrimPrefix(msg.Payload, "retire:"))
					continue
				}
				service.notifyAll()
			}
		}
	}()

	serveErr := make(chan error, 1)
	go func() {
		if err := grpcServer.Serve(listener); err != nil && err != grpc.ErrServerStopped {
			serveErr <- err
		}
	}()
	go func() {
		select {
		case <-ctxCancel.Done():
		case err := <-serveErr:
			if err != nil {
				log.Printf("E! IBEX gRPC server stopped: %v", err)
			}
		}
	}()

	clean := func() {
		cancel()
		grpcServer.Stop()
		activeBusMu.Lock()
		if activeBus == bus {
			activeBus = nil
		}
		activeBusMu.Unlock()
	}
	return clean, nil
}
