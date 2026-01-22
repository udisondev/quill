package core

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/quill-im/quill/pkg/proto/core/v1"
)

// mockNodeSender — mock реализация NodeSender для тестов.
type mockNodeSender struct {
	responses map[string]*pb.NodeEnvelopeResponse
	errors    map[string]error
	calls     []string
}

func newMockNodeSender() *mockNodeSender {
	return &mockNodeSender{
		responses: make(map[string]*pb.NodeEnvelopeResponse),
		errors:    make(map[string]error),
	}
}

func (m *mockNodeSender) SendToNode(_ context.Context, nodeEnv *pb.NodeEnvelope) (*pb.NodeEnvelopeResponse, error) {
	m.calls = append(m.calls, nodeEnv.GetTargetNodeId())

	if err, ok := m.errors[nodeEnv.GetTargetNodeId()]; ok {
		return nil, err
	}

	if resp, ok := m.responses[nodeEnv.GetTargetNodeId()]; ok {
		return resp, nil
	}

	return &pb.NodeEnvelopeResponse{Delivered: true}, nil
}

// mockLocalDeliverer — mock реализация LocalDeliverer для тестов.
type mockLocalDeliverer struct {
	delivered bool
	err       error
	calls     int
}

func (m *mockLocalDeliverer) DeliverLocal(_ context.Context, _ *pb.Envelope) (bool, error) {
	m.calls++
	return m.delivered, m.err
}

func TestRouter_Route_RecipientNotFound(t *testing.T) {
	connMap := NewConnMap()
	sender := newMockNodeSender()
	deliverer := &mockLocalDeliverer{}

	router := NewRouter(RouterConfig{NodeID: "node1"}, connMap, sender, deliverer)

	pk := testPubkey(1)
	env := &pb.Envelope{
		ToPubkey: pk[:],
	}

	_, err := router.Route(context.Background(), env)
	if !errors.Is(err, ErrRecipientNotFound) {
		t.Errorf("Route() error = %v, want ErrRecipientNotFound", err)
	}
}

func TestRouter_Route_LocalDelivery(t *testing.T) {
	connMap := NewConnMap()
	pk := testPubkey(1)
	connMap.Add(pk, "node1") // клиент на текущей ноде

	sender := newMockNodeSender()
	deliverer := &mockLocalDeliverer{delivered: true}

	router := NewRouter(RouterConfig{NodeID: "node1"}, connMap, sender, deliverer)

	env := &pb.Envelope{
		ToPubkey: pk[:],
	}

	result, err := router.Route(context.Background(), env)
	if err != nil {
		t.Errorf("Route() error = %v", err)
	}

	if !result.DeliveredLocally {
		t.Error("Route() DeliveredLocally = false, want true")
	}

	if deliverer.calls != 1 {
		t.Errorf("DeliverLocal calls = %d, want 1", deliverer.calls)
	}

	if len(sender.calls) != 0 {
		t.Errorf("SendToNode calls = %d, want 0", len(sender.calls))
	}
}

func TestRouter_Route_RemoteDelivery(t *testing.T) {
	connMap := NewConnMap()
	pk := testPubkey(1)
	connMap.Add(pk, "node2") // клиент на другой ноде

	sender := newMockNodeSender()
	deliverer := &mockLocalDeliverer{}

	router := NewRouter(RouterConfig{NodeID: "node1"}, connMap, sender, deliverer)

	env := &pb.Envelope{
		ToPubkey: pk[:],
	}

	result, err := router.Route(context.Background(), env)
	if err != nil {
		t.Errorf("Route() error = %v", err)
	}

	if result.DeliveredLocally {
		t.Error("Route() DeliveredLocally = true, want false")
	}

	if len(result.SentToNodes) != 1 || result.SentToNodes[0] != "node2" {
		t.Errorf("Route() SentToNodes = %v, want [node2]", result.SentToNodes)
	}

	if len(sender.calls) != 1 {
		t.Errorf("SendToNode calls = %d, want 1", len(sender.calls))
	}
}

func TestRouter_Route_MultipleNodes(t *testing.T) {
	connMap := NewConnMap()
	pk := testPubkey(1)
	connMap.Add(pk, "node1") // клиент на текущей ноде
	connMap.Add(pk, "node2") // и на другой

	sender := newMockNodeSender()
	deliverer := &mockLocalDeliverer{delivered: true}

	router := NewRouter(RouterConfig{NodeID: "node1"}, connMap, sender, deliverer)

	env := &pb.Envelope{
		ToPubkey: pk[:],
	}

	result, err := router.Route(context.Background(), env)
	if err != nil {
		t.Errorf("Route() error = %v", err)
	}

	if !result.DeliveredLocally {
		t.Error("Route() DeliveredLocally = false, want true")
	}

	if len(result.SentToNodes) != 1 {
		t.Errorf("Route() SentToNodes len = %d, want 1", len(result.SentToNodes))
	}
}

func TestRouter_Route_AllNodesFailed(t *testing.T) {
	connMap := NewConnMap()
	pk := testPubkey(1)
	connMap.Add(pk, "node2")

	sender := newMockNodeSender()
	sender.errors["node2"] = errors.New("connection refused")

	deliverer := &mockLocalDeliverer{}

	router := NewRouter(RouterConfig{NodeID: "node1"}, connMap, sender, deliverer)

	env := &pb.Envelope{
		ToPubkey: pk[:],
	}

	result, err := router.Route(context.Background(), env)
	if !errors.Is(err, ErrTargetNodeUnavailable) {
		t.Errorf("Route() error = %v, want ErrTargetNodeUnavailable", err)
	}

	if len(result.Errors) != 1 {
		t.Errorf("Route() Errors len = %d, want 1", len(result.Errors))
	}
}

func TestRouter_Route_PartialSuccess(t *testing.T) {
	connMap := NewConnMap()
	pk := testPubkey(1)
	connMap.Add(pk, "node2")
	connMap.Add(pk, "node3")

	sender := newMockNodeSender()
	sender.errors["node2"] = errors.New("connection refused")
	// node3 успешно

	deliverer := &mockLocalDeliverer{}

	router := NewRouter(RouterConfig{NodeID: "node1"}, connMap, sender, deliverer)

	env := &pb.Envelope{
		ToPubkey: pk[:],
	}

	result, err := router.Route(context.Background(), env)
	if err != nil {
		t.Errorf("Route() error = %v, want nil (partial success)", err)
	}

	if len(result.Errors) != 1 {
		t.Errorf("Route() Errors len = %d, want 1", len(result.Errors))
	}

	if len(result.SentToNodes) != 1 || result.SentToNodes[0] != "node3" {
		t.Errorf("Route() SentToNodes = %v, want [node3]", result.SentToNodes)
	}
}

func TestRouter_HandleNodeEnvelope_WrongTarget(t *testing.T) {
	connMap := NewConnMap()
	sender := newMockNodeSender()
	deliverer := &mockLocalDeliverer{delivered: true}

	router := NewRouter(RouterConfig{NodeID: "node1"}, connMap, sender, deliverer)

	nodeEnv := &pb.NodeEnvelope{
		TargetNodeId: "node2", // не наша нода
	}

	resp := router.HandleNodeEnvelope(context.Background(), nodeEnv)
	if resp.GetDelivered() {
		t.Error("HandleNodeEnvelope() Delivered = true, want false")
	}

	if resp.GetError() != pb.DeliveryError_DELIVERY_ERROR_RECIPIENT_NOT_FOUND {
		t.Errorf("HandleNodeEnvelope() Error = %v, want RECIPIENT_NOT_FOUND", resp.GetError())
	}
}

func TestRouter_HandleNodeEnvelope_Success(t *testing.T) {
	connMap := NewConnMap()
	sender := newMockNodeSender()
	deliverer := &mockLocalDeliverer{delivered: true}

	router := NewRouter(RouterConfig{NodeID: "node1"}, connMap, sender, deliverer)

	// Создаём envelope
	toPubkey := testPubkey(1)
	fromPubkey := testPubkey(2)
	env := &pb.Envelope{
		ToPubkey:   toPubkey[:],
		FromPubkey: fromPubkey[:],
		Nonce:      123,
	}
	envBytes, _ := proto.Marshal(env)

	nodeEnv := &pb.NodeEnvelope{
		TargetNodeId: "node1",
		SourceNodeId: "node2",
		Envelope:     envBytes,
	}

	resp := router.HandleNodeEnvelope(context.Background(), nodeEnv)
	if !resp.GetDelivered() {
		t.Errorf("HandleNodeEnvelope() Delivered = false, want true, error: %s", resp.GetErrorMessage())
	}

	if deliverer.calls != 1 {
		t.Errorf("DeliverLocal calls = %d, want 1", deliverer.calls)
	}
}

func TestRouter_InvalidPubkey(t *testing.T) {
	connMap := NewConnMap()
	sender := newMockNodeSender()
	deliverer := &mockLocalDeliverer{}

	router := NewRouter(RouterConfig{NodeID: "node1"}, connMap, sender, deliverer)

	env := &pb.Envelope{
		ToPubkey: []byte{1, 2, 3}, // неверный размер
	}

	_, err := router.Route(context.Background(), env)
	if err == nil {
		t.Error("Route() error = nil, want error for invalid pubkey")
	}
}
