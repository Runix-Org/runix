package calculator

import (
	"bytes"
	"io"
	"os"
	"os/exec"
)

func (s *runtimeSuite) TestConcurrentProcesses() {
	if cache := os.Getenv("RUNIX_CALCULATOR_SHARED_CACHE"); cache != "" {
		s.T().Setenv("XDG_CACHE_HOME", cache)
		var start [1]byte
		_, err := os.Stdin.Read(start[:])
		s.Require().NoError(err)
		state := Shared().Probe()
		s.Equal(Available, state.Status, state.Detail)
		return
	}
	executable, err := os.Executable()
	s.Require().NoError(err)
	const workers = 4
	commands := make([]*exec.Cmd, workers)
	gates := make([]io.WriteCloser, workers)
	outputs := make([]bytes.Buffer, workers)
	for i := range workers {
		commands[i] = s.command(executable, "-test.run=^TestRuntimeSuite$/^TestConcurrentProcesses$")
		commands[i].Env = append(os.Environ(), "RUNIX_CALCULATOR_SHARED_CACHE="+os.Getenv("XDG_CACHE_HOME"))
		commands[i].Stdout = &outputs[i]
		commands[i].Stderr = &outputs[i]
		gates[i], err = commands[i].StdinPipe()
		s.Require().NoError(err)
		s.Require().NoError(commands[i].Start())
	}
	for _, gate := range gates {
		_, err = gate.Write([]byte{1})
		s.NoError(err)
		s.NoError(gate.Close())
	}
	for i, command := range commands {
		s.NoError(command.Wait(), "%s", outputs[i].String())
	}
	state := Shared().Probe()
	s.Equal(Available, state.Status, state.Detail)
}
