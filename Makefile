.PHONY: build run backends test clean fmt vet

BINARY := loadbalancer
CMD     := ./cmd/loadbalancer

build:
	go build -o bin/$(BINARY) $(CMD)

run: build
	LB_CONFIG=config/config.json ./bin/$(BINARY)

run-debug: build
	LB_DEBUG=1 LB_CONFIG=config/config.json ./bin/$(BINARY)

run-least-conn: build
	LB_CONFIG=config/config.json LB_ALGORITHM=least_conn ./bin/$(BINARY)

run-ip-hash: build
	LB_CONFIG=config/config.json LB_ALGORITHM=ip_hash ./bin/$(BINARY)

backends:
	@echo "Starting backend servers..."
	go run backends/server.go -port 3001 -name backend-1 &
	go run backends/server.go -port 3002 -name backend-2 &
	go run backends/server.go -port 3003 -name backend-3 &
	@echo "Backends started on :3001, :3002, :3003"

failing-backend:
	go run backends/server.go -port 3004 -name failing-backend -fail &

slow-backend:
	go run backends/server.go -port 3005 -name slow-backend -latency 2s &

stop-backends:
	@pkill -f "server.go" 2>/dev/null || true
	@echo "Backends stopped"

test:
	go test ./...

test-verbose:
	go test -v ./...

smoke:
	@echo "\n── Sending 9 requests (watch round-robin distribution) ──"
	@for i in 1 2 3 4 5 6 7 8 9; do \
		echo "Request $$i:"; \
		curl -s http://localhost:8080/ | python3 -m json.tool 2>/dev/null || \
		curl -s http://localhost:8080/; \
		echo; \
	done

metrics:
	@curl -s http://localhost:8080/lb-metrics | python3 -m json.tool

fmt:
	gofmt -w .

vet:
	go vet ./...

clean:
	rm -rf bin/
