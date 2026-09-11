#!/usr/bin/env bash
# Pull the mining page and its JavaScript so the contract address, RPC endpoint
# and preimage layout can be read off the real thing instead of guessed.
#
# Run this on YOUR machine - a sandboxed agent usually cannot reach the site.
#
#   ./scripts/recon.sh https://hashcats.fun/mine ./recon
#
# Then look at recon/findings.txt and share it, or feed the values straight into
# hcminer's --contract / --sig-* flags.
set -euo pipefail

URL="${1:-https://hashcats.fun/mine}"
OUT="${2:-./recon}"
BASE="$(printf '%s' "$URL" | sed -E 's#(https?://[^/]+).*#\1#')"

mkdir -p "$OUT/js"
echo "fetching $URL"
curl -fsSL -A 'Mozilla/5.0' "$URL" -o "$OUT/page.html"

# Every same-origin or relative script the page loads.
grep -oE 'src="[^"]+\.js[^"]*"' "$OUT/page.html" \
  | sed -E 's/^src="//; s/"$//' \
  | sort -u \
  | while read -r src; do
      case "$src" in
        http*) url="$src" ;;
        //*)   url="https:$src" ;;
        /*)    url="$BASE$src" ;;
        *)     url="$BASE/$src" ;;
      esac
      name="$(printf '%s' "$url" | tr '/:?&=' '_____')"
      echo "  $url"
      curl -fsSL -A 'Mozilla/5.0' "$url" -o "$OUT/js/$name.js" || echo "  (failed)"
    done

{
  echo "=== 20-byte hex (contract / token addresses) ==="
  grep -rhoE '0x[0-9a-fA-F]{40}' "$OUT" | sort | uniq -c | sort -rn | head -40

  echo
  echo "=== 32-byte hex (targets, salts, hard-coded challenges) ==="
  grep -rhoE '0x[0-9a-fA-F]{64}' "$OUT" | sort -u | head -20

  echo
  echo "=== rpc / chain endpoints ==="
  grep -rhoE 'https?://[a-zA-Z0-9._/-]*(rpc|chain|node|infura|alchemy|drpc|ankr)[a-zA-Z0-9._/-]*' "$OUT" | sort -u | head -30

  echo
  echo "=== chain id ==="
  grep -rhoE '[Cc]hain[Ii]d"?\s*[:=]\s*[0-9]+' "$OUT" | sort -u | head -20

  echo
  echo "=== hashing / mining call sites (check the preimage order here) ==="
  grep -rhoE '(keccak256|solidityPacked|encodePacked|soliditySha3|toUtf8Bytes)\([^)]{0,200}' "$OUT/js" | sort -u | head -40

  echo
  echo "=== function names that look like the contract ABI ==="
  grep -rhoE '"(function|event) [a-zA-Z_][a-zA-Z0-9_]*\([^"]*\)[^"]*"' "$OUT/js" | sort -u | head -60

  echo
  echo "=== words worth grepping by hand ==="
  grep -rhoiE '(nonce|target|difficulty|challenge|lastWork|epoch|mintPrice|blockhash)[a-zA-Z]*' "$OUT/js" | sort | uniq -c | sort -rn | head -30
} > "$OUT/findings.txt"

echo
echo "wrote $OUT/findings.txt"
echo "the JS is usually minified - 'npx prettier --write $OUT/js' makes the mining loop readable"
