// tcpfile: minimal TCP file sender/receiver used as the Linux TCP baseline
// (Reno, CUBIC, BBR) for the RUFT milestone tests.
//
//	tcpfile recv -listen 10.0.3.2:9001 -out /tmp/x/file.bin
//	tcpfile send -to 10.0.3.2:9001 -cc cubic file.bin
//
// The sender exits only after the receiver has written the whole file and
// replied with one byte, so its run time covers full delivery, like RUFT's
// wait for FIN-ACK. The sender prints the congestion control the kernel
// actually used (read back with getsockopt) as proof of the baseline.
package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"time"
	"unsafe"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "send":
		send(os.Args[2:])
	case "recv":
		recv(os.Args[2:])
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: tcpfile send -to HOST:PORT [-cc cubic] FILE | tcpfile recv -listen HOST:PORT -out PATH")
	os.Exit(2)
}

func die(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "tcpfile: "+format+"\n", a...)
	os.Exit(1)
}

func send(args []string) {
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	to := fs.String("to", "", "receiver address HOST:PORT")
	cc := fs.String("cc", "cubic", "TCP congestion control (reno, cubic, bbr)")
	fs.Parse(args)
	if *to == "" || fs.NArg() != 1 {
		usage()
	}
	f, err := os.Open(fs.Arg(0))
	if err != nil {
		die("%v", err)
	}
	defer f.Close()

	var setErr error
	d := net.Dialer{Control: func(_, _ string, c syscall.RawConn) error {
		err := c.Control(func(fd uintptr) {
			setErr = syscall.SetsockoptString(int(fd), syscall.IPPROTO_TCP, syscall.TCP_CONGESTION, *cc)
		})
		if err != nil {
			return err
		}
		return setErr
	}}

	start := time.Now()
	conn, err := d.Dial("tcp", *to)
	if err != nil {
		die("dial: %v", err)
	}
	tc := conn.(*net.TCPConn)
	used := readCC(tc)

	n, err := io.Copy(tc, f)
	if err != nil {
		die("send: %v", err)
	}
	if err := tc.CloseWrite(); err != nil {
		die("closewrite: %v", err)
	}
	ack := make([]byte, 1)
	if _, err := io.ReadFull(tc, ack); err != nil {
		die("no completion ack from receiver: %v", err)
	}
	tc.Close()
	el := time.Since(start).Seconds()
	fmt.Printf("cc=%s bytes=%d seconds=%.4f goodput_mbps=%.3f\n", used, n, el, float64(n)*8/el/1e6)
}

func readCC(tc *net.TCPConn) string {
	rc, err := tc.SyscallConn()
	if err != nil {
		return "unknown"
	}
	buf := make([]byte, 16)
	l := uint32(len(buf))
	var errno syscall.Errno
	rc.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall6(syscall.SYS_GETSOCKOPT, fd, syscall.IPPROTO_TCP,
			syscall.TCP_CONGESTION, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&l)), 0)
	})
	if errno != 0 {
		return "unknown"
	}
	for i, b := range buf[:l] {
		if b == 0 {
			return string(buf[:i])
		}
	}
	return string(buf[:l])
}

func recv(args []string) {
	fs := flag.NewFlagSet("recv", flag.ExitOnError)
	listen := fs.String("listen", "", "address to listen on HOST:PORT")
	out := fs.String("out", "", "output file path")
	fs.Parse(args)
	if *listen == "" || *out == "" {
		usage()
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		die("listen: %v", err)
	}
	conn, err := ln.Accept()
	ln.Close()
	if err != nil {
		die("accept: %v", err)
	}
	defer conn.Close()

	tmp := *out + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		die("%v", err)
	}
	n, err := io.Copy(f, conn)
	if err != nil {
		die("recv: %v", err)
	}
	if err := f.Close(); err != nil {
		die("%v", err)
	}
	if err := os.Rename(tmp, *out); err != nil {
		die("%v", err)
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		die("ack: %v", err)
	}
	fmt.Printf("bytes=%d\n", n)
}
