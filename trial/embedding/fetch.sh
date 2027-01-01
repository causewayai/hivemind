#!/bin/sh
# Downloads the models the trial measures, at fixed revisions, into $1.
#   ./fetch.sh DIR            every model
#   ./fetch.sh DIR MODEL...   only these
set -eu
dir=${1:?usage: fetch.sh DIR [MODEL...]}
shift
[ $# -gt 0 ] || set -- all-MiniLM-L6-v2 all-MiniLM-L6-v2-int8 bge-small-en-v1.5 snowflake-arctic-embed-xs nomic-embed-text-v1.5
for name in "$@"; do
	weights=onnx/model.onnx
	case $name in
	all-MiniLM-L6-v2) repo=sentence-transformers/$name rev=1110a243fdf4706b3f48f1d95db1a4f5529b4d41 ;;
	all-MiniLM-L6-v2-int8)
		repo=sentence-transformers/all-MiniLM-L6-v2 rev=1110a243fdf4706b3f48f1d95db1a4f5529b4d41
		weights=onnx/model_qint8_arm64.onnx # runs on any processor
		;;
	bge-small-en-v1.5) repo=BAAI/$name rev=5c38ec7c405ec4b44b94cc5a9bb96e735b38267a ;;
	snowflake-arctic-embed-xs) repo=Snowflake/$name rev=d8c86521100d3556476a063fc2342036d45c106f ;;
	nomic-embed-text-v1.5) repo=nomic-ai/$name rev=e9b6763023c676ca8431644204f50c2b100d9aab ;;
	*) echo "unknown model $name" >&2; exit 2 ;;
	esac
	mkdir -p "$dir/$name"
	for file in $weights tokenizer.json; do
		out=$dir/$name/$(basename "$file")
		[ "$file" != "$weights" ] || out=$dir/$name/model.onnx
		[ -s "$out" ] || { curl -fsSL -o "$out.part" "https://huggingface.co/$repo/resolve/$rev/$file" && mv "$out.part" "$out"; }
	done
done
