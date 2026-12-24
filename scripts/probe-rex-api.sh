#!/usr/bin/env bash
set -euo pipefail
rex version
rex run --help
rex send --help
rex session ls --json
if [[ -n "${REX_BLOCK:-}" ]]; then
  rex block ls -s "$REX_BLOCK" --json
  rex block call -b "$REX_BLOCK" program_status
fi
