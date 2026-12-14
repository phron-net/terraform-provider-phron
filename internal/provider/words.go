package provider

// The words a configuration and the state use for the API's enums and timestamps, both ways, in one place.

import (
	"fmt"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

func tierToProto(s string) (phronv1.ServerTier, error) {
	switch strings.ToLower(s) {
	case "", "shared":
		return phronv1.ServerTier_SERVER_TIER_SHARED, nil
	case "dedicated":
		return phronv1.ServerTier_SERVER_TIER_DEDICATED, nil
	case "lite":
		return phronv1.ServerTier_SERVER_TIER_LITE, nil
	}
	return phronv1.ServerTier_SERVER_TIER_UNSPECIFIED, fmt.Errorf("tier must be \"shared\", \"dedicated\" or \"lite\", got %q", s)
}

func tierFromProto(t phronv1.ServerTier) string {
	switch t {
	case phronv1.ServerTier_SERVER_TIER_DEDICATED:
		return "dedicated"
	case phronv1.ServerTier_SERVER_TIER_LITE:
		return "lite"
	}
	return "shared"
}

func uplinkToProto(s string) (phronv1.ServerUplink, error) {
	switch strings.ToLower(s) {
	case "", "1gbps":
		return phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED, nil
	case "10gbps":
		return phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED, nil
	}
	return phronv1.ServerUplink_SERVER_UPLINK_UNSPECIFIED, fmt.Errorf("uplink must be \"1gbps\" or \"10gbps\", got %q", s)
}

// uplinkFromProto never answers UNSPECIFIED: the API's default is the 1 Gbps uplink.
func uplinkFromProto(u phronv1.ServerUplink) string {
	if u == phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED {
		return "10gbps"
	}
	return "1gbps"
}

func firmwareToProto(s string) phronv1.ServerFirmware {
	switch s {
	case "bios":
		return phronv1.ServerFirmware_SERVER_FIRMWARE_BIOS
	case "uefi":
		return phronv1.ServerFirmware_SERVER_FIRMWARE_UEFI
	case "uefi_secure":
		return phronv1.ServerFirmware_SERVER_FIRMWARE_UEFI_SECURE
	}
	return phronv1.ServerFirmware_SERVER_FIRMWARE_UNSPECIFIED
}

// firmwareWord is the configuration word of a firmware; "" for UNSPECIFIED (a Server of a platform Operating System).
func firmwareWord(f phronv1.ServerFirmware) string {
	if f == phronv1.ServerFirmware_SERVER_FIRMWARE_UNSPECIFIED {
		return ""
	}
	return enumWord("SERVER_FIRMWARE_", f.String())
}

func customOSStateWord(s phronv1.CustomOperatingSystemState) string {
	return enumWord("CUSTOM_OPERATING_SYSTEM_STATE_", s.String())
}

// lbEnum turns a word such as "lb11" into its enum number: LOAD_BALANCER_TYPE_LB11 is 1. An unknown word is 0, the
// UNSPECIFIED value of every load balancer enum.
func lbEnum(prefix, word string, values map[string]int32) int32 {
	return values[prefix+strings.ToUpper(word)]
}

// rfc3339 renders a timestamp as RFC 3339 in UTC; an unset one is "".
func rfc3339(ts *timestamppb.Timestamp) string {
	if ts == nil {
		return ""
	}
	return ts.AsTime().UTC().Format(time.RFC3339)
}

// enumWord turns SERVER_STATE_RUNNING into "running".
func enumWord(prefix, name string) string {
	return strings.ToLower(strings.TrimPrefix(name, prefix))
}

func presetToProto(s string) (phronv1.StoragePermissionPreset, error) {
	switch s {
	case "full":
		return phronv1.StoragePermissionPreset_STORAGE_PERMISSION_PRESET_FULL, nil
	case "read_write_objects":
		return phronv1.StoragePermissionPreset_STORAGE_PERMISSION_PRESET_READ_WRITE_OBJECTS, nil
	case "read_only_objects":
		return phronv1.StoragePermissionPreset_STORAGE_PERMISSION_PRESET_READ_ONLY_OBJECTS, nil
	}
	return phronv1.StoragePermissionPreset_STORAGE_PERMISSION_PRESET_UNSPECIFIED,
		fmt.Errorf("preset must be \"full\", \"read_write_objects\" or \"read_only_objects\", got %q", s)
}
