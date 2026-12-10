module github.com/aurimasniekis/terraform-provider-terralink/sdk/adapters/fasthttp

go 1.26.0

require (
	github.com/aurimasniekis/terraform-provider-terralink/sdk v0.0.0-00010101000000-000000000000
	github.com/valyala/fasthttp v1.82.0
)

require (
	github.com/klauspost/compress v1.20.5 // indirect
	github.com/molecule-man/go-brrr v1.3.2-0.20261101111244-7f3bd1ff320b // indirect
	github.com/valyala/bytebufferpool v1.0.0 // indirect
	golang.org/x/tools v0.52.0 // indirect
)

// Until the SDK is tagged, build against the copy in this repository.
replace github.com/aurimasniekis/terraform-provider-terralink/sdk => ../..
