package pgp

import (
	"fmt"
	"io"
	"os"
)

// Output receives messages and gpg tool output of signers and verifiers.
// aptly.Progress implements it.
type Output interface {
	Printf(msg string, a ...interface{})
	PrintfStdErr(msg string, a ...interface{})
}

// OutputSetter is implemented by signers and verifiers which can send their output somewhere else
// than stdout/stderr of the process
type OutputSetter interface {
	SetOutput(out Output)
}

// SetOutput sets output of signer or verifier, if supported
func SetOutput(v interface{}, out Output) {
	if setter, ok := v.(OutputSetter); ok {
		setter.SetOutput(out)
	}
}

var (
	_ OutputSetter = &GpgSigner{}
	_ OutputSetter = &GpgVerifier{}
	_ OutputSetter = &GoSigner{}
	_ OutputSetter = &GoVerifier{}
)

type stdOutput struct{}

func (stdOutput) Printf(msg string, a ...interface{}) {
	fmt.Printf(msg, a...)
}

func (stdOutput) PrintfStdErr(msg string, a ...interface{}) {
	fmt.Fprintf(os.Stderr, msg, a...)
}

func outputOrDefault(out Output) Output {
	if out == nil {
		return stdOutput{}
	}
	return out
}

type outputWriter struct {
	out    Output
	stderr bool
}

func (w outputWriter) Write(p []byte) (int, error) {
	if w.stderr {
		w.out.PrintfStdErr("%s", p)
	} else {
		w.out.Printf("%s", p)
	}
	return len(p), nil
}

// outputWriters returns writers for stdout and stderr of an external tool
func outputWriters(out Output) (io.Writer, io.Writer) {
	if out == nil {
		return os.Stdout, os.Stderr
	}
	return outputWriter{out: out}, outputWriter{out: out, stderr: true}
}
