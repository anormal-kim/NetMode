package tunnel

import (
	"io"
	"os"
)

// Device is a packet-oriented TUN device. Each ReadPacket returns one IP
// packet (without a link-layer header) and each WritePacket injects one IP
// packet into the operating system's network stack.
type Device interface {
	ReadPacket(buf []byte) (int, error)
	WritePacket(pkt []byte) (int, error)
	Close() error
}

// FDDevice adapts an OS file descriptor that speaks raw IP packets, such as a
// Linux /dev/net/tun descriptor or an Android VpnService TUN descriptor.
type FDDevice struct {
	file *os.File
}

// NewFDDevice takes ownership of file and closes it when Close is called.
func NewFDDevice(file *os.File) *FDDevice {
	return &FDDevice{file: file}
}

// ReadPacket reads one IP packet from the descriptor.
func (d *FDDevice) ReadPacket(buf []byte) (int, error) {
	return d.file.Read(buf)
}

// WritePacket writes one IP packet to the descriptor.
func (d *FDDevice) WritePacket(pkt []byte) (int, error) {
	n, err := d.file.Write(pkt)
	if err == nil && n != len(pkt) {
		err = io.ErrShortWrite
	}
	return n, err
}

// Close closes the underlying descriptor.
func (d *FDDevice) Close() error {
	return d.file.Close()
}
