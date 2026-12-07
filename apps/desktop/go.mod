module github.com/encore-karaoke/encore/apps/desktop

go 1.27.3

require (
	github.com/egoist/mygo v0.11.1
	github.com/encore-karaoke/encore/core v0.0.0
)

require (
	github.com/ebitengine/purego v0.11.1 // indirect
	golang.org/x/net v0.59.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)

replace github.com/encore-karaoke/encore/core => ../../core
