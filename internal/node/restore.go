package node

// RestoreVolumeScript replaces a volume's contents with a tar stream so that a failed restore
// leaves the previous data in place. It extracts into a staging directory on the same volume,
// which needs free space for the archive, and swaps the contents with renames only after the
// archive extracted completely. If an earlier restore stopped during the swap, it first puts
// the previous data back.
const RestoreVolumeScript = `set -eu
cd /data
prev=.aven-restore-previous
next=.aven-restore-incoming
move_entries() {
  find "$1" -mindepth 1 -maxdepth 1 ! -name "$prev" ! -name "$next" -exec sh -c 'mv -- "$@" "$0"' "$2" {} +
}
if [ -d "$prev" ]; then
  find . -mindepth 1 -maxdepth 1 ! -name "$prev" ! -name "$next" -exec rm -rf -- {} +
  move_entries "$prev" .
  rmdir "$prev"
fi
rm -rf "$next"
mkdir "$next"
if ! tar -C "$next" -xpf -; then
  rm -rf "$next"
  echo "the archive could not be extracted; the volume keeps its previous data" >&2
  exit 1
fi
mkdir "$prev"
move_entries . "$prev"
move_entries "$next" .
rmdir "$next"
rm -rf "$prev"`
