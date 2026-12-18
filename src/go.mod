module github.com/shllai/shll-cli

go 1.22

require (
	github.com/shllai/shll-cli/src/telemetry v0.0.0
	github.com/spf13/cobra v1.10.2
	github.com/spf13/pflag v1.0.9
	golang.org/x/term v0.27.0
)

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	golang.org/x/sys v0.28.0 // indirect
)

// The sender is a module of its own so the other tools can import it. shll
// always builds the copy in this tree.
replace github.com/shllai/shll-cli/src/telemetry => ./telemetry
