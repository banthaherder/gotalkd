BINDIR ?= /usr/local/bin

.PHONY: build test run install clean

build:
	go build -o gotalkd .
	go build -o talktest ./cmd/talktest

test:
	go test ./...

# Run on the real ntalk port (518); needs root.
run: build
	sudo ./gotalkd

install: build
	sudo install -m 0755 gotalkd $(BINDIR)/gotalkd

clean:
	rm -f gotalkd talktest
