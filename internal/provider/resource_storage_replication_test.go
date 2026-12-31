package provider

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// fakeReplicationService holds one rule and one replicated location.
type fakeReplicationService struct {
	*fakeStorageService
	rule  *phronv1.StorageReplicationRule
	whole *phronv1.StorageLocationReplication
}

func (f *fakeReplicationService) CreateStorageReplicationRule(_ context.Context, req *connect.Request[phronv1.CreateStorageReplicationRuleRequest]) (*connect.Response[phronv1.CreateStorageReplicationRuleResponse], error) {
	m := req.Msg
	f.rule = &phronv1.StorageReplicationRule{
		Id: "rule-1", Source: m.GetSource(), Destination: m.GetDestination(), KeyPrefix: m.GetKeyPrefix(),
		ReplicateDeletes: m.GetReplicateDeletes(), State: phronv1.StorageReplicationState_STORAGE_REPLICATION_STATE_SETTING_UP,
	}
	return connect.NewResponse(&phronv1.CreateStorageReplicationRuleResponse{Rule: f.rule}), nil
}

func (f *fakeReplicationService) UpdateStorageReplicationRule(_ context.Context, req *connect.Request[phronv1.UpdateStorageReplicationRuleRequest]) (*connect.Response[phronv1.UpdateStorageReplicationRuleResponse], error) {
	f.rule.ReplicateDeletes = req.Msg.GetReplicateDeletes()
	f.rule.State = phronv1.StorageReplicationState_STORAGE_REPLICATION_STATE_COPYING
	if req.Msg.GetPaused() {
		f.rule.State = phronv1.StorageReplicationState_STORAGE_REPLICATION_STATE_PAUSED
	}
	return connect.NewResponse(&phronv1.UpdateStorageReplicationRuleResponse{Rule: f.rule}), nil
}

func (f *fakeReplicationService) CreateStorageLocationReplication(_ context.Context, req *connect.Request[phronv1.CreateStorageLocationReplicationRequest]) (*connect.Response[phronv1.CreateStorageLocationReplicationResponse], error) {
	f.whole = &phronv1.StorageLocationReplication{
		Id: "whole-1", SourceLocation: req.Msg.GetSourceLocation(), DestinationLocation: req.Msg.GetDestinationLocation(),
		SourceDedicatedHiveId: req.Msg.GetSourceDedicatedHiveId(), DestinationDedicatedHiveId: req.Msg.GetDestinationDedicatedHiveId(),
	}
	return connect.NewResponse(&phronv1.CreateStorageLocationReplicationResponse{LocationReplication: f.whole}), nil
}

func (f *fakeReplicationService) ListStorageReplicationRules(context.Context, *connect.Request[phronv1.ListStorageReplicationRulesRequest]) (*connect.Response[phronv1.ListStorageReplicationRulesResponse], error) {
	out := &phronv1.ListStorageReplicationRulesResponse{}
	if f.rule != nil {
		out.Rules = append(out.Rules, f.rule)
	}
	if f.whole != nil {
		out.LocationReplications = append(out.LocationReplications, f.whole)
	}
	return connect.NewResponse(out), nil
}

func TestStorageReplicationRule(t *testing.T) {
	ctx := context.Background()
	fake := &fakeReplicationService{fakeStorageService: newFakeStorageService()}
	r := &storageReplicationRuleResource{clients: newTestClients(t, nil, fake)}
	m := &storageReplicationRuleModel{
		SourceBucket: types.StringValue("t1-data"), DestinationBucket: types.StringValue("t2-data"),
		KeyPrefix: types.StringValue("db/"), ReplicateDeletes: types.BoolValue(true), Paused: types.BoolValue(true),
	}
	created, err := r.doCreate(ctx, m)
	if err != nil || !created {
		t.Fatalf("create: created=%v err=%v", created, err)
	}
	if m.ID.ValueString() != "rule-1" || m.State.ValueString() != "paused" || !m.Paused.ValueBool() || !m.ReplicateDeletes.ValueBool() {
		t.Fatalf("a rule created paused must end paused with its other settings: %+v", m)
	}
	m.Paused = types.BoolValue(false)
	if err := r.doUpdate(ctx, m, nil); err != nil || m.State.ValueString() != "copying" {
		t.Fatalf("resume: state=%q err=%v", m.State.ValueString(), err)
	}
	fake.rule.State = phronv1.StorageReplicationState_STORAGE_REPLICATION_STATE_FAILING
	fake.rule.Failure = phronv1.StorageReplicationFailure_STORAGE_REPLICATION_FAILURE_VERSIONING_OFF
	if gone, err := r.doRead(ctx, m); err != nil || gone || m.Failure.ValueString() != "versioning_off" || m.Paused.ValueBool() {
		t.Fatalf("read: gone=%v err=%v %+v", gone, err, m)
	}
	fake.rule = nil
	if gone, err := r.doRead(ctx, m); err != nil || !gone {
		t.Fatalf("a removed rule must be reported gone: gone=%v err=%v", gone, err)
	}
}

func TestStorageReplicationRuleOfDedicatedStorage(t *testing.T) {
	ctx := context.Background()
	fake := &fakeReplicationService{fakeStorageService: newFakeStorageService()}
	r := &storageReplicationRuleResource{clients: newTestClients(t, nil, fake)}
	m := &storageReplicationRuleModel{
		SourceBucket: types.StringValue("data"), DestinationBucket: types.StringValue("data"), DestDedicated: types.StringValue("hive-1"),
		KeyPrefix: types.StringValue(""), ReplicateDeletes: types.BoolValue(false), Paused: types.BoolValue(false),
	}
	if created, err := r.doCreate(ctx, m); err != nil || !created {
		t.Fatalf("create: created=%v err=%v", created, err)
	}
	if got := fake.rule.GetDestination().GetDedicatedHiveId(); got != "hive-1" || fake.rule.GetSource().GetDedicatedHiveId() != "" {
		t.Fatalf("the dedicated storage must be sent for its own side only: %v", fake.rule)
	}
	imported := &storageReplicationRuleModel{ID: m.ID}
	if gone, err := r.doRead(ctx, imported); err != nil || gone || imported.DestDedicated.ValueString() != "hive-1" || !imported.SourceDedicated.IsNull() {
		t.Fatalf("read after import: gone=%v err=%v %+v", gone, err, imported)
	}
}

func TestStorageReplicationRuleToAnotherProvider(t *testing.T) {
	ctx := context.Background()
	fake := &fakeReplicationService{fakeStorageService: newFakeStorageService()}
	r := &storageReplicationRuleResource{clients: newTestClients(t, nil, fake)}
	m := &storageReplicationRuleModel{
		SourceBucket: types.StringValue("t1-data"), DestinationBucket: types.StringValue("away"),
		DestEndpoint: types.StringValue("https://s3.example.com"), DestRegion: types.StringValue("eu"),
		DestAccessKeyID: types.StringValue("AKID"), DestSecretKey: types.StringValue("secret"),
		KeyPrefix: types.StringValue(""), ReplicateDeletes: types.BoolValue(false), Paused: types.BoolValue(false),
	}
	if created, err := r.doCreate(ctx, m); err != nil || !created {
		t.Fatalf("create: created=%v err=%v", created, err)
	}
	sent := fake.rule.GetDestination().GetExternal()
	if sent.GetEndpoint() != "https://s3.example.com" || sent.GetRegion() != "eu" || sent.GetKey().GetSecretAccessKey() != "secret" {
		t.Fatalf("the provider and its key must be sent: %v", sent)
	}
	same := *m
	if same.sendsKey(m) {
		t.Fatal("an unchanged key is not sent again")
	}
	rotated := *m
	rotated.DestSecretKey = types.StringValue("new")
	paused := *m
	paused.Paused = types.BoolValue(true)
	forgotten := *m
	forgotten.Failure = types.StringValue("key_needed")
	if !rotated.sendsKey(m) || !same.sendsKey(&paused) || !same.sendsKey(&forgotten) || paused.sendsKey(m) {
		t.Fatal("a new key, a resume and a missing key send it; a pause does not")
	}
}

func TestStorageLocationReplication(t *testing.T) {
	ctx := context.Background()
	fake := &fakeReplicationService{fakeStorageService: newFakeStorageService()}
	r := &storageLocationReplicationResource{clients: newTestClients(t, nil, fake)}
	m := &storageLocationReplicationModel{
		SourceLocation: types.StringValue("fsn1"), DestinationLocation: types.StringValue("hel1"), ReplicateDeletes: types.BoolValue(false),
	}
	if err := r.doCreate(ctx, m); err != nil || m.ID.ValueString() != "whole-1" {
		t.Fatalf("create: err=%v %+v", err, m)
	}
	fake.whole.UncoveredBuckets, fake.whole.UncoveredReason = 1, "t1-old: no room"
	if gone, err := r.doRead(ctx, m); err != nil || gone || m.UncoveredBuckets.ValueInt64() != 1 {
		t.Fatalf("read: gone=%v err=%v %+v", gone, err, m)
	}
	fake.whole = nil
	if gone, err := r.doRead(ctx, m); err != nil || !gone {
		t.Fatalf("gone=%v err=%v", gone, err)
	}

	dedicated := &storageLocationReplicationModel{
		SourceDedicated: types.StringValue("hive-1"), DestinationLocation: types.StringValue("hel1"),
		ReplicateDeletes: types.BoolValue(false),
	}
	if err := r.doCreate(ctx, dedicated); err != nil || dedicated.SourceDedicated.ValueString() != "hive-1" || !dedicated.DestDedicated.IsNull() {
		t.Fatalf("a dedicated source: err=%v %+v", err, dedicated)
	}
}
