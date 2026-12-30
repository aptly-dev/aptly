# needs ronn (Debian package `ronn`)

all: generate

generate:
	go run ../_man/gen.go

# generate without showing the result
build:
	MAN_NO_VIEW=1 go run ../_man/gen.go

.PHONY: all generate build
