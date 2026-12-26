package fakes

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/machine"
)

// Machine is what the host reports: Info, as set by the test.
type Machine struct{ Info machine.Info }

// Read returns Info.
func (f *Machine) Read() machine.Info { return f.Info }
