package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Jlz0/XrayX/internal/version"
)

func init() {
	rootCmd.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print the XrayX version, the linked Xray-core version and build info",
		Run: func(cmd *cobra.Command, args []string) {
			showVersion()
		},
	})
}

// showVersion prints the full version block.
//
// The Xray-core line is not decoration: XrayX is a panel backend and its proxy
// security fixes arrive solely through the linked Xray-core version, so every
// bug report and every upgrade check starts here.
func showVersion() {
	fmt.Print(version.Full())
}
