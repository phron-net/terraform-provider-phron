package provider

import (
	"context"
	"fmt"
	"os"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

func TestValidCacheSizeGiB(t *testing.T) {
	for n, want := range map[int64]bool{
		0: false, 49: false, 50: true, 55: false, 60: true,
		2040: true, 2041: false, 2045: false, 2048: true, 2050: false,
	} {
		if got := validCacheSizeGiB(n); got != want {
			t.Errorf("validCacheSizeGiB(%d) = %v, want %v", n, got, want)
		}
	}
}

// A create, a resize or a change ends when the File System serves its Mounts; the states that end it in failure
// carry the reason, and the others keep the wait going.
func TestFileSystemSettled(t *testing.T) {
	for _, c := range []struct {
		state phronv1.FileSystemState
		done  bool
		err   bool
	}{
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_ACTIVE, true, false},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_DEGRADED, true, false},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_PROVISIONING, false, false},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_RESIZING, false, false},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_FAILED, false, true},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_STOPPED, false, true},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_DELETING, false, true},
	} {
		done, err := fileSystemSettled(&phronv1.FileSystem{State: c.state, StateReason: "why"})
		if done != c.done || (err != nil) != c.err {
			t.Errorf("state %v: done=%v err=%v, want done=%v err=%v", c.state, done, err, c.done, c.err)
		}
	}
}

func TestFileSystemGone(t *testing.T) {
	for _, c := range []struct {
		state phronv1.FileSystemState
		gone  bool
	}{
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_ACTIVE, false},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_RESIZING, false},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_DELETING, true},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_FAILED, true},
	} {
		if got := fileSystemGone(&phronv1.FileSystem{State: c.state}); got != c.gone {
			t.Errorf("fileSystemGone(%v) = %v, want %v", c.state, got, c.gone)
		}
	}
}

func TestApplyFileSystem(t *testing.T) {
	var m fileSystemModel
	applyFileSystem(&m, &phronv1.FileSystem{
		Id:               "fs-1",
		Name:             "shared",
		WorkspaceId:      "ws-1",
		Location:         "fsn1",
		Bucket:           "uploads",
		CacheSizeGib:     50,
		State:            phronv1.FileSystemState_FILE_SYSTEM_STATE_ACTIVE,
		PrivateNetworkId: "pn-1",
		StorageKeyId:     "key-1",
		Price:            &phronv1.FileSystemPrice{Currency: "EUR", HourlyPrice: "0.01"},
	})
	if m.ID.ValueString() != "fs-1" || m.Name.ValueString() != "shared" || m.Bucket.ValueString() != "uploads" {
		t.Errorf("identity not copied: %+v", m)
	}
	if m.CacheSizeGiB.ValueInt64() != 50 || m.State.ValueString() != "active" {
		t.Errorf("cache or state not copied: cache=%v state=%v", m.CacheSizeGiB, m.State)
	}
	if m.HourlyPrice.ValueString() != "0.01" || m.Currency.ValueString() != "EUR" {
		t.Errorf("price not copied: %v %v", m.HourlyPrice, m.Currency)
	}
	if m.PrivateNetworkID.ValueString() != "pn-1" || m.StorageKeyID.ValueString() != "key-1" {
		t.Errorf("network or key not copied: %v %v", m.PrivateNetworkID, m.StorageKeyID)
	}
}

func TestApplyFileSystemMount(t *testing.T) {
	var m fileSystemMountModel
	applyFileSystemMount(&m, &phronv1.Mount{
		Id:           "mnt-1",
		FileSystemId: "fs-1",
		ServerId:     "srv-1",
		Path:         "/mnt/shared",
		State:        phronv1.MountState_MOUNT_STATE_ATTACHED,
	})
	if m.ID.ValueString() != "mnt-1" || m.FileSystemID.ValueString() != "fs-1" || m.ServerID.ValueString() != "srv-1" {
		t.Errorf("identity not copied: %+v", m)
	}
	if m.Path.ValueString() != "/mnt/shared" || m.State.ValueString() != "attached" {
		t.Errorf("path or state not copied: %v %v", m.Path, m.State)
	}
}

// Both resources declare a schema the framework accepts; an invalid one fails the whole provider at plan time.
func TestFileSystemSchemasAreValid(t *testing.T) {
	for name, r := range map[string]fwresource.Resource{
		"phron_file_system":       NewFileSystemResource(),
		"phron_file_system_mount": NewFileSystemMountResource(),
	} {
		var resp fwresource.SchemaResponse
		r.Schema(context.Background(), fwresource.SchemaRequest{}, &resp)
		if d := resp.Schema.ValidateImplementation(context.Background()); d.HasError() {
			t.Errorf("%s: schema is invalid: %v", name, d)
		}
	}
}

// The File System acceptance tests need a bucket that already exists (its full name), which the test does not
// destroy, and a Location (fsn1 or hel1). The Mount test also needs a stopped Server in that Location.
func testAccFileSystemEnv(t *testing.T) (bucket, location string) {
	t.Helper()
	bucket, location = os.Getenv("PHRON_TEST_BUCKET"), os.Getenv("PHRON_TEST_LOCATION")
	if bucket == "" || location == "" {
		t.Skip("set PHRON_TEST_BUCKET (an existing bucket's full name) and PHRON_TEST_LOCATION (fsn1 or hel1)")
	}
	return bucket, location
}

func testAccFileSystemConfig(bucket, location string, cacheGiB int) string {
	return fmt.Sprintf(`
provider "phron" {}

resource "phron_file_system" "test" {
  name           = "tf-acc-fs"
  location       = %q
  bucket         = %q
  cache_size_gib = %d
}
`, location, bucket, cacheGiB)
}

func TestAccFileSystem(t *testing.T) {
	bucket, location := testAccFileSystemEnv(t)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccFileSystemConfig(bucket, location, 50),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("phron_file_system.test", "state", "active"),
					resource.TestCheckResourceAttr("phron_file_system.test", "cache_size_gib", "50"),
					resource.TestCheckResourceAttrSet("phron_file_system.test", "private_network_id"),
				),
			},
			{
				Config: testAccFileSystemConfig(bucket, location, 60),
				Check:  resource.TestCheckResourceAttr("phron_file_system.test", "cache_size_gib", "60"),
			},
		},
	})
}

func TestAccFileSystemMount(t *testing.T) {
	bucket, location := testAccFileSystemEnv(t)
	serverID := os.Getenv("PHRON_TEST_STOPPED_SERVER_ID")
	if serverID == "" {
		t.Skip("set PHRON_TEST_STOPPED_SERVER_ID to a stopped Server in the same Location")
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccFileSystemConfig(bucket, location, 50) + fmt.Sprintf(`
resource "phron_file_system_mount" "test" {
  file_system_id = phron_file_system.test.id
  server_id      = %q
}
`, serverID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("phron_file_system_mount.test", "path", "/mnt/tf-acc-fs"),
					resource.TestCheckResourceAttr("phron_file_system_mount.test", "state", "attached"),
				),
			},
		},
	})
}
