package nodelink

import (
	"context"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	heartbeatInterval = 30 * time.Second
	handshakeTime     = 10 * time.Second
	databaseTime      = 10 * time.Second
	refreshInterval   = time.Minute
	// offlineAfter is the time for Sentinel to connect again, for example with a new credential, before the Node counts as unreachable.
	offlineAfter = 15 * time.Second
	// startTime is the time for all Sentinels to connect after the start of the server.
	startTime = 2 * time.Minute
	stopTime  = 5 * time.Second
	// reconnectAfter is the hint for Sentinel when the server stops.
	reconnectAfter = 5
)

// supported are the capabilities that Coolify accepts. These are missing until Coolify can answer Sentinel: the output of
// "workload.terminal.v1", and the file downloads of the imports.
var supported = slices.DeleteFunc(slices.Concat(
	[]string{
		protocol.CapabilitySystemPing, protocol.CapabilitySystemInfo, protocol.CapabilityContainerList, protocol.CapabilityWorkloadDeploy,
		protocol.CapabilityWorkloadResources, protocol.CapabilityWorkloadLifecycle, protocol.CapabilityWorkloadHealthcheck,
		protocol.CapabilityWorkloadSecrets, protocol.CapabilityWorkloadSecretsOwner, protocol.CapabilityWorkloadRollingDeploy,
		protocol.CapabilityWorkloadInstances, protocol.CapabilityWorkloadReconcile, protocol.CapabilityLogsRead, protocol.CapabilityContainerLogs, protocol.CapabilityTrustBundleUpdate,
	},
	protocol.NetworkCapabilities[:], protocol.BuildCapabilities[:], protocol.VolumeCapabilities[:], protocol.DatabaseCapabilities[:],
	protocol.StackCapabilities[:], protocol.ExecCapabilities[:],
), func(capability string) bool {
	return capability == protocol.CapabilityWorkloadTerminal || capability == protocol.CapabilityDatabaseImport || capability == protocol.CapabilityVolumeImport
})

// Server has the streams of the Sentinels. It is the Link of the program that it runs in.
type Server struct {
	controlv1.UnimplementedAgentServer
	service     *apiwrite.Service
	events      Events
	connections connections
	certificate atomic.Pointer[tls.Certificate]
	stopping    context.Context
	background  sync.WaitGroup
}

func NewServer(service *apiwrite.Service, events Events) *Server {
	return &Server{service: service, events: events, connections: connections{nodes: map[string]*connection{}}}
}

func (s *Server) Do(ctx context.Context, node string, command *controlv1.Command) (*controlv1.CommandResult, error) {
	connection := s.connections.get(node)
	if connection == nil {
		return nil, ErrOffline
	}
	return connection.do(ctx, command)
}

// Serve answers the Sentinels and the other programs of Coolify until ctx ends. It opens no port before the instance uses Nodes.
func (s *Server) Serve(ctx context.Context) error {
	for {
		used, err := s.inUse(ctx)
		if err != nil {
			return err
		}
		if used {
			break
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(10 * time.Second):
		}
	}
	ctx, stop := context.WithCancel(ctx)
	s.stopping = ctx
	defer s.background.Wait()
	defer stop()
	// Without a certificate, each TLS handshake fails, and Sentinel tries again.
	if err := s.refreshCertificate(ctx); err != nil {
		log.Printf("ERROR  nodes: no certificate for the connections of servers: %v", err)
	}
	socket, err := listenSocket(config.Get().Nodes.Socket)
	if err != nil {
		return err
	}
	defer socket.Close()
	listener, err := net.Listen("tcp", config.Get().Nodes.Listen)
	if err != nil {
		return err
	}
	server := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			if certificate := s.certificate.Load(); certificate != nil {
				return certificate, nil
			}
			return nil, errors.New("no certificate")
		}})),
		grpc.MaxRecvMsgSize(protocol.MaxMessageBytes), grpc.MaxSendMsgSize(protocol.MaxMessageBytes),
		// Everybody can connect, so a client gets few resources before its login.
		grpc.ConnectionTimeout(handshakeTime), grpc.MaxConcurrentStreams(8), grpc.MaxHeaderListSize(16<<10),
		grpc.KeepaliveParams(keepalive.ServerParameters{MaxConnectionIdle: 30 * time.Second, Time: 30 * time.Second, Timeout: 10 * time.Second}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 5 * time.Second, PermitWithoutStream: true}),
	)
	controlv1.RegisterAgentServer(server, s)
	log.Printf("server: Nodes connect on %s", listener.Addr())

	ended := make(chan error, 2)
	s.background.Go(func() { ended <- server.Serve(listener) })
	s.background.Go(func() { ended <- s.serveSocket(ctx, socket) })
	s.background.Go(func() { s.refresh(ctx) })
	s.background.Go(func() { s.findOffline(ctx) })
	select {
	case <-ctx.Done():
		err = nil
	case err = <-ended:
	}
	stop() // Each stream sends a hint to its Sentinel and ends.
	killed := time.AfterFunc(stopTime, server.Stop)
	server.GracefulStop()
	killed.Stop()
	return err
}

// Stream is the connection of one Sentinel.
func (s *Server) Stream(stream grpc.BidiStreamingServer[controlv1.AgentMessage, controlv1.ControlMessage]) error {
	ctx := stream.Context()
	sender, err := s.authenticate(ctx)
	if err != nil {
		return err
	}
	// Recv returns when this function returns, so the reader always ends.
	received, closed := make(chan *controlv1.AgentMessage), make(chan struct{})
	go func() {
		defer close(closed)
		for {
			message, err := stream.Recv()
			if err != nil {
				return
			}
			select {
			case received <- message:
			case <-ctx.Done():
				return
			}
		}
	}()
	var hello *controlv1.Hello
	select {
	case message := <-received:
		hello = message.GetHello()
	case <-closed:
	case <-time.After(handshakeTime):
	}
	if hello == nil || hello.GetServerId() != sender.node || hello.GetSentinelVersion() == "" || len(hello.GetSentinelVersion()) > 100 {
		return status.Error(codes.InvalidArgument, "a valid Hello must be the first message")
	}
	version, ok := protocol.SelectProtocol(protocol.ProtocolMin, protocol.ProtocolMax, hello.GetProtocolMin(), hello.GetProtocolMax())
	if !ok {
		return status.Error(codes.FailedPrecondition, "protocol mismatch")
	}
	accepted := protocol.IntersectCapabilities(supported, hello.GetCapabilities(), supported)
	// The connection exists before the row says so, or markOffline could overwrite it. Commands wait for the writer below, because the
	// first message must be the Welcome.
	c := newConnection(sender.node, accepted)
	s.connections.add(c)
	defer s.disconnected(c)
	if err := s.connected(ctx, sender.node, hello, accepted); err != nil {
		log.Printf("ERROR  nodes: cannot store the connection of %s: %v", sender.node, err)
		return status.Error(codes.Unavailable, "try again")
	}
	id := uuid.New().String()
	if err := stream.Send(&controlv1.ControlMessage{Message: &controlv1.ControlMessage_Welcome{Welcome: &controlv1.Welcome{
		ConnectionId: id, ProtocolVersion: version, HeartbeatIntervalSeconds: uint32(heartbeatInterval / time.Second),
		AcceptedCapabilities: accepted, ServerTimeUnixMs: time.Now().UnixMilli(),
	}}}); err != nil {
		return err
	}
	log.Printf("nodes: %s is connected (Sentinel %s)", sender.node, hello.GetSentinelVersion())
	written := make(chan struct{})
	go func() {
		defer close(written)
		defer c.end()
		for {
			select {
			case message := <-c.outgoing:
				if stream.Send(message) != nil {
					return
				}
			case <-c.ended:
				return
			}
		}
	}()
	go s.watch(ctx, c, sender)
	s.background.Go(func() { s.handleEvents(c) })
	c.tell(event{connected: true, set: Set{hello.GetWorkloadGeneration(), hello.GetWorkloadSetHash()}})
	if s.receive(ctx, c, id, received, closed) {
		c.end()
		select {
		case <-written:
			_ = stream.Send(&controlv1.ControlMessage{Message: &controlv1.ControlMessage_ShutdownHint{ShutdownHint: &controlv1.ShutdownHint{
				Reason: "shutdown", ReconnectAfterSeconds: reconnectAfter,
			}}})
		case <-time.After(time.Second): // The writer waits for a Sentinel that does not read.
		}
	}
	return nil
}

// receive reads the stream until it ends. It returns true when the server stops.
func (s *Server) receive(ctx context.Context, c *connection, id string, received <-chan *controlv1.AgentMessage, closed <-chan struct{}) bool {
	silent := time.NewTimer(3 * heartbeatInterval)
	defer silent.Stop()
	for {
		select {
		case <-s.stopping.Done():
			return true
		case <-ctx.Done():
			return false
		case <-closed:
			return false
		case <-c.ended:
			return false
		case <-silent.C:
			return false
		case message := <-received:
			silent.Reset(3 * heartbeatInterval)
			switch content := message.GetMessage().(type) {
			case *controlv1.AgentMessage_Heartbeat:
				if content.Heartbeat.GetConnectionId() != id {
					return false
				}
				c.tell(event{set: Set{content.Heartbeat.GetWorkloadGeneration(), content.Heartbeat.GetWorkloadSetHash()}})
			case *controlv1.AgentMessage_WorkloadStatus:
				c.tell(event{status: content.WorkloadStatus})
			case *controlv1.AgentMessage_RuntimeChanged:
				c.tell(event{runtime: true})
			case *controlv1.AgentMessage_CommandResult:
				c.finish(content.CommandResult.GetCommandId(), content.CommandResult)
			case *controlv1.AgentMessage_Hello:
				return false
			}
			// A newer Sentinel can send unknown messages.
		}
	}
}

func (s *Server) authenticate(ctx context.Context) (claims, error) {
	refused := status.Error(codes.Unauthenticated, "invalid credential")
	headers, _ := metadata.FromIncomingContext(ctx)
	values := headers.Get("authorization")
	if len(values) != 1 {
		return claims{}, refused
	}
	credential, bearer := strings.CutPrefix(values[0], "Bearer ")
	sender, valid := readCredential(s.service.Crypt, credential, time.Now())
	if !bearer || !valid {
		return claims{}, refused
	}
	allowed, err := s.allowed(ctx, sender)
	if err != nil {
		return claims{}, status.Error(codes.Unavailable, "try again")
	}
	if !allowed {
		return claims{}, refused
	}
	return sender, nil
}

// watch ends the connection of a Node that was deleted or got another token.
func (s *Server) watch(ctx context.Context, c *connection, sender claims) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.ended:
			return
		case <-ticker.C:
			// The connection stays when the database does not answer.
			if allowed, err := s.allowed(ctx, sender); err == nil && !allowed {
				log.Printf("nodes: %s has another token or was deleted, so its connection ends", c.node)
				c.end()
			}
		}
	}
}

func (s *Server) disconnected(c *connection) {
	s.connections.remove(c)
	if s.stopping.Err() != nil {
		return // The Node connects again after the restart.
	}
	s.background.Go(func() {
		select {
		case <-s.stopping.Done():
		case <-time.After(offlineAfter):
			s.markOffline(c.node)
		}
	})
}

// findOffline marks the Nodes that did not connect again after a restart.
func (s *Server) findOffline(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(startTime):
	}
	var nodes []string
	if err := s.unit(ctx, func(u *apiwrite.Unit) (err error) {
		nodes, err = models.Pluck[models.Node, string](u.Ctx, "uuid", "id", "is_reachable")
		return err
	}); err != nil {
		log.Printf("WARN  nodes: cannot read the servers: %v", err)
	}
	for _, node := range nodes {
		s.markOffline(node)
	}
}

func (s *Server) refresh(ctx context.Context) {
	ticker := time.NewTicker(refreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.refreshCertificate(ctx); err != nil && ctx.Err() == nil {
				log.Printf("ERROR  nodes: cannot renew the certificate for the connections of servers: %v", err)
			}
		}
	}
}
