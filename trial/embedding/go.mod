// The embedding trial for issue #19. It is a module of its own so that none of
// its dependencies reach the daemon, its go.mod or the released binaries.
module github.com/causewayai/hivemind/trial/embedding

go 1.27

require (
	github.com/causewayai/hivemind v0.0.0
	github.com/gomlx/compute v0.1.49
	github.com/gomlx/go-huggingface v0.4.58
	github.com/gomlx/gomlx v0.28.57
	github.com/gomlx/onnx-gomlx v0.5.54
	github.com/yalue/onnxruntime_go v1.26.0
)

require (
	github.com/asg017/sqlite-vec-go-bindings v0.0.1-alpha.36 // indirect
	github.com/go-logr/logr v1.4.3 // indirect
	github.com/gofrs/flock v0.13.0 // indirect
	github.com/gomlx/compute-onnx v0.1.50 // indirect
	github.com/gomlx/exceptions v0.0.3 // indirect
	github.com/google/jsonschema-go v0.4.3 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/mattn/go-sqlite3 v1.14.22 // indirect
	github.com/modelcontextprotocol/go-sdk v1.9.1 // indirect
	github.com/pkg/errors v0.9.1 // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	github.com/segmentio/asm v1.1.3 // indirect
	github.com/segmentio/encoding v0.5.4 // indirect
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	golang.org/x/exp v0.0.0-20260908205506-85c1c2202aba // indirect
	golang.org/x/oauth2 v0.35.0 // indirect
	golang.org/x/sync v0.23.0 // indirect
	golang.org/x/sys v0.48.0 // indirect
	golang.org/x/text v0.38.0 // indirect
	golang.org/x/time v0.15.0 // indirect
	google.golang.org/protobuf v1.36.11 // indirect
	k8s.io/klog/v2 v2.140.0 // indirect
)

replace github.com/causewayai/hivemind => ../..

// GoMLX's modules ask for a newer onnxruntime_go, which we do not use through
// them. v1.25.0 is the last that works with ONNX Runtime 1.23.
replace github.com/yalue/onnxruntime_go => github.com/yalue/onnxruntime_go v1.25.0
