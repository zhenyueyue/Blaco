package colabscripts

import _ "embed"

//go:embed bootstrap.py
var BootstrapPy string

//go:embed idle_guard.py
var IdleGuardPy string

//go:embed cpu_prep.py
var CPUPrepPy string
