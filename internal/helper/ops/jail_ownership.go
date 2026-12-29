package ops

import (
	"context"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
)

func findJailRecord(file *helper.OwnershipFile, id, ref string) int {
	for index, record := range file.Records {
		if record.Kind != "jail" {
			continue
		}
		if id != "" && record.ID == id {
			return index
		}
		if ref != "" && (record.Name == ref || record.ID == ref) {
			return index
		}
	}
	return -1
}

func claimJail(ctx context.Context, call *Call, id, name string) (bool, error) {
	created := false
	err := call.Framework.UpdateOwnership(ctx, func(file *helper.OwnershipFile) error {
		for _, record := range file.Records {
			if record.Kind != "jail" || (record.ID != id && record.Name != name) {
				continue
			}
			if record.OwnerUID != call.Peer.UID {
				return protocol.ErrorDetail{
					Code: protocol.CodeNotOwner, Message: "jail is owned by another operator",
				}
			}
			if record.ID != id || record.Name != name {
				return protocol.ErrorDetail{
					Code: protocol.CodeConflict, Message: "jail identity does not match ownership",
				}
			}
			return nil
		}
		record, err := call.Framework.NewOwnership(call.Peer, "jail", id, name, "", "active")
		if err != nil {
			return err
		}
		file.Records = append(file.Records, record)
		created = true
		return nil
	})
	return created, err
}

func authorizeJail(call *Call, id, ref string) error {
	file, err := call.Framework.State().LoadOwnership()
	if err != nil {
		return err
	}
	index := findJailRecord(&file, id, ref)
	if index < 0 {
		return nil
	}
	return authorizeOwnerUID(call.Peer, file.Records[index].OwnerUID)
}

func authorizeJailRename(call *Call, id, ref, newName string) error {
	file, err := call.Framework.State().LoadOwnership()
	if err != nil {
		return err
	}
	index := findJailRecord(&file, id, ref)
	if index >= 0 {
		if err := authorizeOwnerUID(call.Peer, file.Records[index].OwnerUID); err != nil {
			return err
		}
	}
	for recordIndex, record := range file.Records {
		if recordIndex != index && record.Kind == "jail" && record.Name == newName {
			return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "jail name is already owned"}
		}
	}
	return nil
}

func renameJailOwnership(ctx context.Context, call *Call, id, ref, newName string) error {
	return call.Framework.UpdateOwnership(ctx, func(file *helper.OwnershipFile) error {
		index := findJailRecord(file, id, ref)
		if index < 0 {
			return nil
		}
		record := &file.Records[index]
		if err := authorizeOwnerUID(call.Peer, record.OwnerUID); err != nil {
			return err
		}
		for recordIndex, other := range file.Records {
			if recordIndex != index && other.Kind == "jail" && other.Name == newName {
				return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "jail name is already owned"}
			}
		}
		record.Name = newName
		record.UpdatedAt = call.Framework.Now()
		return nil
	})
}

func removeJailOwnership(ctx context.Context, call *Call, id, ref string) error {
	return call.Framework.UpdateOwnership(ctx, func(file *helper.OwnershipFile) error {
		index := findJailRecord(file, id, ref)
		if index < 0 {
			return nil
		}
		if err := authorizeOwnerUID(call.Peer, file.Records[index].OwnerUID); err != nil {
			return err
		}
		file.Records = append(file.Records[:index], file.Records[index+1:]...)
		return nil
	})
}

func visibleJails(call *Call, runtimes []jail.Runtime) ([]jail.Runtime, error) {
	if call.Peer.UID == 0 {
		return runtimes, nil
	}
	file, err := call.Framework.State().LoadOwnership()
	if err != nil {
		return nil, err
	}
	owned := make(map[string]bool)
	for _, record := range file.Records {
		if record.Kind == "jail" && record.OwnerUID == call.Peer.UID {
			owned[record.Name] = true
		}
	}
	visible := make([]jail.Runtime, 0, len(runtimes))
	for _, runtime := range runtimes {
		if owned[runtime.Name] {
			visible = append(visible, runtime)
		}
	}
	return visible, nil
}
