#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."
if [[ $# -ne 1 || ! $1 =~ ^[0-9a-fA-F]{7,40}$ ]]; then
    printf 'Usage: bash tools/release/submission-report.sh <evaluation-commit-sha>\n' >&2
    exit 2
fi

sha=$(git rev-parse --verify "$1^{commit}")
git show "$sha:SUBMISSION.md" | sed "s/^Target Commit Hash: \[SELECTED_EVALUATION_COMMIT\]/Target Commit Hash: $sha/"
