package command

import "github.com/geo-gaussian/harry/internal/helper"

// newHelperClient is a seam so command tests never open the helper socket.
var newHelperClient = func() (*helper.Client, error) {
	return helper.NewClient(helper.ClientOptions{})
}
