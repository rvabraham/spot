package cli

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"

	"github.com/spf13/cobra"
)

func (t *endpoint) newForwardShareCommand() *cobra.Command {
	var f forwardOneFlags
	cmd := &cobra.Command{Use: "share URL|PORT", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		target, bind, err := f.parse(args[0])
		if err != nil {
			return err
		}
		spec := forwardSpec{listen: netip.AddrPortFrom(bind, f.port).String(), connect: net.JoinHostPort(target.host, strconv.Itoa(int(target.port)))}
		return t.forwardRun(cmd, f.session, []forwardSpec{spec}, func(addr net.Addr) error {
			port := uint16(addr.(*net.TCPAddr).Port)
			host := serverForwardHost(bind, t)
			address := net.JoinHostPort(host, strconv.Itoa(int(port)))
			if target.isURL {
				address = target.at(host, port)
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), address)
			return err
		})
	}}
	f.register(cmd)
	return cmd
}
