package protocol

import "strings"

const operationCatalogue = `helper.info helper.repair host.probe host.setup.plan host.setup.apply
zfs.ensure_dataset zfs.exists zfs.list zfs.snapshot zfs.snapshot_exists zfs.list_snapshots zfs.clone
zfs.diff zfs.mount zfs.unmount zfs.destroy zfs.rename zfs.get_property zfs.set_property
image.materialize image.remove image.commit image.diff image.export image.import build.prepare
build.apply build.run build.publish build.cleanup
jail.list jail.start jail.stop jail.remove jail.exec jail.attach jail.copy jail.top jail.rename
jail.pause jail.unpause jail.wait jail.prune
volume.create volume.remove volume.mount volume.unmount volume.prune limits.apply limits.clear
network.create network.connect network.disconnect network.inspect network.list network.remove network.prune
observe.stats observe.df observe.system`

var allowedOperations = func() map[string]struct{} {
	set := make(map[string]struct{})
	for _, name := range strings.Fields(operationCatalogue) {
		set[name] = struct{}{}
	}
	return set
}()

func IsOperationAllowed(name string) bool {
	_, ok := allowedOperations[name]
	return ok
}
