package ops

import (
	"regexp"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

const (
	maxBuildManifestBytes = 8 << 20
	maxBuildContextFileID = 1 << 20
	buildManifestStream   = 1
)

var buildDigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func invalidBuildArgument(message string) error {
	return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: message}
}
