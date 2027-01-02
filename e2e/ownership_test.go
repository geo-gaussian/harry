//go:build freebsd

package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/observe"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

func TestHelperOwnershipTransferThroughRepair(t *testing.T) {
	h := requireHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), helperTestTimeout)
	defer cancel()
	cli := quickstartCLIPath(t)
	executable, err := os.Executable()
	mustOK(t, err, "resolving the E2E test binary")
	clientBinary := copySecurityBinary(t, executable, "ownership-client")
	tempRoot, err := os.MkdirTemp("/tmp", "harry-e2e-ownership-")
	mustOK(t, err, "creating ownership policy directory")
	t.Cleanup(func() { _ = os.RemoveAll(tempRoot) })
	mustOK(t, os.Chmod(tempRoot, 0o755), "setting ownership policy directory mode")
	socket := filepath.Join(tempRoot, "potter.sock")
	installRepairPolicy(t, h, helperStateDir, socket)
	_, wheelGID, _ := hostOwnerMode(t, helperSocketPath)
	const operatorUID = uint32(65534)
	operatorCred := &syscall.Credential{
		Uid: operatorUID, Gid: wheelGID, Groups: []uint32{wheelGID},
	}
	const volumeName = "owned-transfer"
	datasetRoot := h.pool
	volumeDataset := h.pool + "/volumes/" + volumeName

	created, err := helperExchange(t, helperSocketPath,
		helperRequestPayload(t, "ownership-create", "volume.create", helper.VolumeCreateParams{
			DatasetRoot: datasetRoot, Name: volumeName, Driver: "local",
		}))
	if err != nil || !created.OK {
		t.Fatalf("root volume create = %+v, %v", created, err)
	}
	var volumeResult helper.VolumeResult
	mustOK(t, json.Unmarshal(created.Result, &volumeResult), "decoding volume result")
	volume := volumeResult.Volume
	if volume.ID == "" || volume.Dataset != volumeDataset {
		t.Fatalf("created volume = %+v", volume)
	}
	removed := false
	t.Cleanup(func() {
		if removed {
			_ = zfs.New(h.host).Destroy(context.Background(), h.pool+"/volumes", true)
			return
		}
		stateDir, openErr := helper.OpenHelperState(helperStateDir,
			filepath.Join(helperStateDir, helper.DefaultAuditLogName), helper.DefaultMaxAuditBytes)
		if openErr == nil {
			if ownership, loadErr := stateDir.LoadOwnership(); loadErr == nil {
				kept := make([]helper.OwnershipRecord, 0, len(ownership.Records))
				for _, record := range ownership.Records {
					if record.Kind == "volume" && record.ID == volume.ID {
						continue
					}
					kept = append(kept, record)
				}
				ownership.Records = kept
				_ = stateDir.SaveOwnership(ownership)
			}
		}
		datasets := zfs.New(h.host)
		_ = datasets.Destroy(context.Background(), volume.Dataset, true)
		_ = datasets.Destroy(context.Background(), h.pool+"/volumes", true)
	})

	dfParams := helper.ObserveDFParams{
		Images: state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion},
		Jails:  state.JailsFile{SchemaVersion: state.JailsSchemaVersion},
		Volumes: state.VolumesFile{
			SchemaVersion: state.VolumesSchemaVersion,
			Volumes:       []jail.Volume{volume},
		},
	}
	operatorObserve := func(id string) helper.ObserveDFResult {
		payload := helperRequestPayload(t, id, "observe.df", dfParams)
		response := rawHelperResponse(ctx, t, clientBinary, operatorCred, helperSocketPath, payload)
		if !response.OK {
			t.Fatalf("%s observe.df failed: %+v", id, response)
		}
		var result helper.ObserveDFResult
		mustOK(t, json.Unmarshal(response.Result, &result), "decoding observe.df")
		return result
	}
	if result := operatorObserve("ownership-observe-before"); len(result.Usage.Volumes.Items) != 0 {
		t.Fatalf("operator saw foreign volume before transfer: %+v", result.Usage.Volumes)
	}
	denied := rawHelperResponse(ctx, t, clientBinary, operatorCred, helperSocketPath,
		helperRequestPayload(t, "ownership-remove-before", "volume.remove",
			helper.VolumeRemoveParams{DatasetRoot: datasetRoot, Ref: volumeName}))
	if denied.Error == nil || denied.Error.Code != protocol.CodeNotOwner {
		t.Fatalf("operator remove before transfer = %+v", denied)
	}
	exists, err := zfs.New(h.host).Exists(ctx, volumeDataset)
	if err != nil || !exists {
		t.Fatalf("dataset before transfer exists=%v err=%v", exists, err)
	}

	transfer := helperRepairResult(t, ctx, cli, "-y",
		"--transfer", "volume:"+volume.ID+"="+"65534")
	requireQuickstartExit(t, transfer, "helper repair transfer volume")
	requireQuickstartOutput(t, transfer.stdout,
		"change: transfer volume ownership "+volume.ID+" ("+volumeName+") from 0 to 65534")
	ownership, err := loadHelperStateOwnership(helperStateDir)
	mustOK(t, err, "loading helper ownership after transfer")
	owned := false
	for _, record := range ownership.Records {
		if record.Kind == "volume" && record.ID == volume.ID {
			if record.OwnerUID != operatorUID {
				t.Fatalf("transferred ownership = %+v", record)
			}
			owned = true
		}
	}
	if !owned {
		t.Fatalf("volume ownership missing after transfer: %+v", ownership.Records)
	}
	auditData, err := os.ReadFile(filepath.Join(helperStateDir, helper.DefaultAuditLogName))
	mustOK(t, err, "reading helper audit log")
	if !auditRecordExists(t, auditData, "helper.repair", volume.ID) {
		t.Fatalf("helper.repair audit record missing for %s:\n%s", volume.ID, auditData)
	}
	if !strings.Contains(string(auditData), "transfer volume ownership from 0 to 65534") {
		t.Fatalf("transfer audit detail missing:\n%s", auditData)
	}
	if result := operatorObserve("ownership-observe-after"); len(result.Usage.Volumes.Items) != 1 ||
		result.Usage.Volumes.Items[0].Name != volumeName ||
		result.Usage.Volumes.Items[0].Status != observe.StatusAvailable {
		t.Fatalf("operator volume usage after transfer = %+v", result.Usage.Volumes)
	}
	removedResponse := rawHelperResponse(ctx, t, clientBinary, operatorCred, helperSocketPath,
		helperRequestPayload(t, "ownership-remove-after", "volume.remove",
			helper.VolumeRemoveParams{DatasetRoot: datasetRoot, Ref: volumeName}))
	if !removedResponse.OK {
		t.Fatalf("operator remove after transfer = %+v", removedResponse)
	}
	removed = true
	if exists, err := zfs.New(h.host).Exists(ctx, volumeDataset); err != nil || exists {
		t.Fatalf("volume dataset remains after operator removal (exists=%v err=%v)", exists, err)
	}
	ownership, err = loadHelperStateOwnership(helperStateDir)
	mustOK(t, err, "loading ownership after removal")
	for _, record := range ownership.Records {
		if record.Kind == "volume" && record.ID == volume.ID {
			t.Fatalf("volume ownership remains after removal: %+v", record)
		}
	}
}
