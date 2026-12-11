module github.com/wrouesnel/tmux-tabbed-terminal

go 1.26.0

require (
	github.com/alecthomas/chroma/v2 v2.27.0
	github.com/alecthomas/kong v1.16.1
	github.com/chigopher/pathlib v0.19.1
	github.com/creack/pty v1.1.24
	github.com/danielgatis/go-vte v1.0.11
	github.com/fsnotify/fsnotify v1.10.1
	github.com/gotk3/gotk3 v0.6.5-0.20251124190141-e7a9e823ca35
	github.com/integralist/go-findroot v0.0.0-20160518114804-ac90681525dc
	github.com/magefile/mage v1.17.2
	github.com/mholt/archiver v3.1.1+incompatible
	github.com/pkg/errors v0.9.1
	github.com/samber/lo v1.53.0
	github.com/wrouesnel/ctxstdio v0.0.0-20260925000958-306c83092f60
	github.com/wrouesnel/go.logutil v0.0.0-20260831004131-2c91cc3e879a
	github.com/wrouesnel/kongutil v0.0.0-20260819130755-29108a76e5f7
	github.com/wrouesnel/stdiomux v0.1.1
	github.com/yuin/goldmark v1.8.7
	github.com/zkrebbekx/go-mermaid v0.1.6
	go.uber.org/zap v1.28.0
	go.yaml.in/yaml/v4 v4.0.0-rc.6
	golang.org/x/mod v0.41.0
	golang.org/x/sys v0.48.0
	golang.org/x/text v0.42.0
)

require (
	github.com/danielgatis/go-utf8 v1.0.1 // indirect
	github.com/dlclark/regexp2/v2 v2.2.1 // indirect
	github.com/dsnet/compress v0.0.1 // indirect
	github.com/frankban/quicktest v1.14.6 // indirect
	github.com/goccy/go-yaml v1.19.2 // indirect
	github.com/golang/snappy v1.0.0 // indirect
	github.com/google/go-cmp v0.7.0 // indirect
	github.com/libp2p/go-buffer-pool v0.0.2 // indirect
	github.com/nwaples/rardecode v1.1.3 // indirect
	github.com/pelletier/go-toml/v2 v2.4.3 // indirect
	github.com/pierrec/lz4 v2.6.1+incompatible // indirect
	github.com/spf13/afero v1.15.0 // indirect
	github.com/srwiley/oksvg v0.0.0-20221011165216-be6e8873101c // indirect
	github.com/srwiley/rasterx v0.0.0-20220730225603-2ab79fcdd4ef // indirect
	github.com/ulikunitz/xz v0.5.17 // indirect
	github.com/xi2/xz v0.0.0-20171230120015-48954b6210f8 // indirect
	github.com/yuseferi/zax/v2 v2.3.5 // indirect
	go.uber.org/multierr v1.11.0 // indirect
	golang.org/x/image v0.45.0 // indirect
	golang.org/x/net v0.60.0 // indirect
)

replace go.yaml.in/yaml/v4 => github.com/wrouesnel/yaml.go-yaml/v4 v4.0.0-20260918015114-84d82f5038cd

// The fork's ttt branch. gotk3 passes callback IDs to C as pointers, which crashes the
// runtime with "invalid pointer found on stack" when a stack is copied mid-call (fixed in
// branch fix-callback-id-pointers, for upstream). It also adds ReleaseStrategy, so
// finalizing GTK objects makes no function value for each.
replace github.com/gotk3/gotk3 => github.com/wrouesnel/gotk3 v0.0.0-20261121100017-bd51e0f16d03

// The fork's ttt branch: the parser hands its performer slices it keeps, rather than
// allocating them for every control sequence, which a terminal's output is full of.
replace github.com/danielgatis/go-vte => github.com/wrouesnel/go-vte v1.0.12-0.20261121130648-a6920cb85e21
