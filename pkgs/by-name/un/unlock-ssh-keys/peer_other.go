//go:build !linux

package main

import "net"

func verifyPeerUID(_ net.Conn) error {
	return nil
}
