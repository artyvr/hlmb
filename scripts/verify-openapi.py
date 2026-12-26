#!/usr/bin/env python3
"""Verify docs/api/openapi.yaml structure, $refs, and parity with backend chi router.

Router discovery:
  - Default: creates a temporary Go test file inside backend/internal/httpapi/
    (unique name, ALWAYS removed in `finally`), runs `go test` which instantiates
    `(&Server{Config: ..., Logger: ...}).NewRouter()` and walks it with `chi.Walk`,
    writing method+route pairs to a temp JSON file outside the repo.
  - `--routes-json FILE`: read pre-captured routes from JSON instead (supports a
    list of "METHOD /path" strings, list of {"method":..., "path":...} dicts, or
    {"routes": [...]}). Useful when running outside a Go checkout.

Requires Python 3 + PyYAML (`python3 -m pip install pyyaml` or distro `python3-yaml`).
"""
from __future__ import annotations

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
from typing import Any

try:
    import yaml  # type: ignore
except ImportError:
    sys.stderr.write(
        "verify-openapi.py: PyYAML is required. Install with distro package "
        "'python3-yaml' or `python3 -m pip install pyyaml`.\n"
    )
    sys.exit(2)

HTTP_METHODS = {"get", "post", "put", "patch", "delete", "head", "options", "trace"}
# Operational endpoints outside the versioned /api/v1 spec are infra probes/scrapers;
# reported separately and not treated as missing API contract by default.
DEFAULT_INFRA_ROUTES = {"GET /healthz", "GET /readyz", "GET /metrics"}

GO_TEST_TEMPLATE = r'''// Code generated temporarily by scripts/verify-openapi.py — DO NOT COMMIT. Auto-deleted.
package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/musicbox/hlmb/backend/internal/config"
)

func TestZZOpenAPIRouteWalkTemp(t *testing.T) {
	out := os.Getenv("MUSICBOX_ROUTES_OUT")
	if out == "" {
		t.Fatal("MUSICBOX_ROUTES_OUT is not set")
	}
	srv := &Server{
		Config:  config.Config{},
		Logger:  slog.Default(),
	}
	handler := srv.NewRouter()
	routesIface, ok := handler.(chi.Routes)
	if !ok {
		t.Fatalf("NewRouter() returned %T which does not implement chi.Routes", handler)
	}
	set := map[string]bool{}
	err := chi.Walk(routesIface, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		set[method+" "+route] = true
		return nil
	})
	if err != nil {
		t.Fatalf("chi.Walk failed: %v", err)
	}
	routes := make([]string, 0, len(set))
	for r := range set {
		routes = append(routes, r)
	}
	sort.Strings(routes)
	f, err := os.Create(out)
	if err != nil {
		t.Fatalf("create output: %v", err)
	}
	if err := json.NewEncoder(f).Encode(routes); err != nil {
		_ = f.Close()
		t.Fatalf("encode routes: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close output: %v", err)
	}
	t.Logf("walked %d unique method+route pairs", len(routes))
}
'''


def resolve_pointer(doc: Any, ref: str) -> Any:
    if not ref.startswith("#/"):
        raise KeyError("not a local fragment ref")
    cur = doc
    for raw_token in ref[2:].split("/"):
        token = raw_token.replace("~1", "/").replace("~0", "~")
        if isinstance(cur, dict):
            if token not in cur:
                raise KeyError(f"missing key {token!r}")
            cur = cur[token]
        elif isinstance(cur, list):
            try:
                idx = int(token)
                cur = cur[idx]
            except (ValueError, IndexError) as exc:
                raise KeyError(f"bad list index {token!r}") from exc
        else:
            raise KeyError(f"cannot descend into non-container at {token!r}")
    return cur


def walk_refs(node: Any, path: str, doc: Any, missing_refs: list[str], external_refs: list[str]) -> None:
    if isinstance(node, dict):
        for k, v in node.items():
            child_path = f"{path}.{k}" if path else str(k)
            if k == "$ref" and isinstance(v, str):
                if v.startswith("#/"):
                    try:
                        resolve_pointer(doc, v)
                    except Exception as exc:  # noqa: BLE001 - report exact ref path
                        missing_refs.append(f"{child_path}: {v} ({exc})")
                else:
                    external_refs.append(f"{child_path}: {v}")
            else:
                walk_refs(v, child_path, doc, missing_refs, external_refs)
    elif isinstance(node, list):
        for i, item in enumerate(node):
            walk_refs(item, f"{path}[{i}]", doc, missing_refs, external_refs)


def normalize_route_path(path: str) -> str:
    if len(path) > 1 and path.endswith("/"):
        path = path.rstrip("/") or "/"
    # chi mounts subrouters at /prefix and /prefix/* — ignore mount wildcard alias
    if path.endswith("/*"):
        path = path[:-2] or "/"
    return path


def shape_of(path: str) -> str:
    return re.sub(r"\{[^{}]+\}", "{}", normalize_route_path(path))


def collect_openapi_operations(doc: dict[str, Any]) -> tuple[dict[tuple[str, str], dict[str, Any]], list[str], list[str]]:
    errors: list[str] = []
    warnings: list[str] = []
    servers = doc.get("servers") or []
    base_url = ""
    if isinstance(servers, list) and servers and isinstance(servers[0], dict):
        base_url = str(servers[0].get("url", "") or "")
    # Only use relative server URL prefix (e.g. /api/v1), not external origin.
    base_prefix = ""
    if base_url.startswith("/"):
        base_prefix = base_url.rstrip("/")
    elif base_url.startswith("http://") or base_url.startswith("https://"):
        from urllib.parse import urlsplit
        base_prefix = urlsplit(base_url).path.rstrip("/")

    ops: dict[tuple[str, str], dict[str, Any]] = {}
    paths = doc.get("paths")
    if not isinstance(paths, dict) or not paths:
        errors.append("OpenAPI `paths` is missing or empty")
        return ops, errors, warnings

    has_root_security = "security" in doc and isinstance(doc.get("security"), list)

    for raw_p, item in paths.items():
        if not isinstance(item, dict):
            errors.append(f"path item {raw_p!r} is not a mapping")
            continue
        if not str(raw_p).startswith("/"):
            errors.append(f"path key {raw_p!r} does not start with '/'")
            continue
        item_servers = item.get("servers")
        eff_base = base_prefix
        if isinstance(item_servers, list) and item_servers and isinstance(item_servers[0], dict):
            u = str(item_servers[0].get("url", "") or "")
            if u.startswith("/"):
                eff_base = u.rstrip("/")
        for m in HTTP_METHODS:
            if m not in item:
                continue
            method = m.upper()
            op = item[m]
            if not isinstance(op, dict):
                errors.append(f"{method} {raw_p}: operation is not a mapping")
                continue
            # Compute effective full route path for router comparison.
            if raw_p == eff_base or (eff_base and raw_p.startswith(eff_base + "/")):
                full_path = normalize_route_path(raw_p)
            elif raw_p in ("/healthz", "/readyz", "/metrics"):
                full_path = normalize_route_path(raw_p)
            elif eff_base:
                full_path = normalize_route_path(eff_base + raw_p)
            else:
                full_path = normalize_route_path(raw_p)

            responses = op.get("responses")
            if not isinstance(responses, dict) or not responses:
                errors.append(f"{method} {raw_p}: missing or empty `responses`")
            else:
                codes = [str(k) for k in responses.keys()]

                def is_success_code(c: str) -> bool:
                    cu = c.upper()
                    if cu == "DEFAULT":
                        return True
                    if len(c) == 3 and c.isdigit() and int(c) < 400:
                        return True  # includes 101 Switching Protocols (WS) and all 2xx
                    return len(cu) == 3 and cu[0] in "12" and cu[1:] == "XX"

                if not any(is_success_code(c) for c in codes):
                    errors.append(f"{method} {raw_p}: responses {codes} has no success (2xx or 101) or default response")

            has_security = ("security" in op and isinstance(op.get("security"), list)) or (
                "security" in item and isinstance(item.get("security"), list)
            )
            if not has_security and not has_root_security:
                warnings.append(
                    f"{method} {raw_p}: no `security` field on operation/path/root "
                    "(add `security: []` explicitly for public endpoints, or securitySchemes refs)"
                )

            key = (method, full_path)
            if key in ops:
                errors.append(f"duplicate operation after prefix mapping: {method} {full_path}")
            ops[key] = op

    return ops, errors, warnings


def parse_routes_payload(payload: Any) -> list[str]:
    if isinstance(payload, dict) and "routes" in payload:
        payload = payload["routes"]
    if not isinstance(payload, list):
        raise ValueError("routes JSON must be a list (or {'routes': [...]})")
    out: list[str] = []
    for entry in payload:
        if isinstance(entry, str):
            parts = entry.split(None, 1)
            if len(parts) != 2:
                raise ValueError(f"invalid route string {entry!r} (expected 'METHOD /path')")
            out.append(f"{parts[0].upper()} {normalize_route_path(parts[1])}")
        elif isinstance(entry, dict):
            method = str(entry["method"]).upper()
            path = normalize_route_path(str(entry.get("path") or entry.get("route")))
            out.append(f"{method} {path}")
        else:
            raise ValueError(f"unsupported route entry {entry!r}")
    return out


def capture_router_routes(root: Path, timeout: int) -> tuple[list[str] | None, list[str]]:
    """Return (routes, notes). Creates and always deletes a temporary Go test file."""
    notes: list[str] = []
    httpapi_dir = root / "backend" / "internal" / "httpapi"
    if not httpapi_dir.is_dir():
        return None, [f"backend httpapi dir not found: {httpapi_dir}"]

    with tempfile.TemporaryDirectory(prefix="musicbox-openapi-") as tmpd:
        out_json = Path(tmpd) / "routes.json"
        # Unique filename so concurrent runs never collide; refuse to overwrite anything.
        test_name = f"zz_openapi_routes_temp_{os.getpid()}_{abs(hash(out_json)) % 100000}_test.go"
        test_path = httpapi_dir / test_name
        created = False
        try:
            fd = os.open(str(test_path), os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o644)
            with os.fdopen(fd, "w", encoding="utf-8") as f:
                f.write(GO_TEST_TEMPLATE)
            created = True
            env = dict(os.environ)
            env["MUSICBOX_ROUTES_OUT"] = str(out_json)
            env.setdefault("CGO_ENABLED", "0")
            cmd = [
                "go",
                "test",
                "./internal/httpapi",
                "-run",
                "^TestZZOpenAPIRouteWalkTemp$",
                "-count=1",
                "-v",
            ]
            proc = subprocess.run(
                cmd,
                cwd=str(root / "backend"),
                env=env,
                capture_output=True,
                text=True,
                timeout=timeout,
            )
            notes.append(proc.stdout.strip())
            if proc.stderr.strip():
                notes.append("stderr:\n" + proc.stderr.strip())
            if proc.returncode != 0 or not out_json.exists():
                notes.append(f"go test route walker exited {proc.returncode}")
                return None, notes
            routes = parse_routes_payload(json.loads(out_json.read_text(encoding="utf-8")))
            return routes, notes
        except subprocess.TimeoutExpired:
            notes.append(f"go test route walker timed out after {timeout}s")
            return None, notes
        finally:
            if created:
                try:
                    test_path.unlink()
                except FileNotFoundError:
                    pass


def main() -> int:
    root_default = Path(__file__).resolve().parent.parent
    parser = argparse.ArgumentParser(description="Verify MusicBox OpenAPI spec and backend route parity")
    parser.add_argument("--spec", default=str(root_default / "docs" / "api" / "openapi.yaml"), help="Path to openapi.yaml")
    parser.add_argument("--root", default=str(root_default), help="Repository root")
    parser.add_argument("--routes-json", help="Pre-captured routes JSON (skips temp Go test)")
    parser.add_argument("--skip-router", action="store_true", help="Only validate OpenAPI file, not router parity")
    parser.add_argument("--include-infra", action="store_true", help="Include /healthz, /readyz, /metrics in strict router parity")
    parser.add_argument("--strict-param-names", action="store_true", help="Fail if path parameter names differ (default: warn)")
    parser.add_argument("--strict-security", action="store_true", help="Fail on missing operation `security` fields")
    parser.add_argument("--timeout", type=int, default=300, help="Timeout seconds for Go test walker")
    args = parser.parse_args()

    root = Path(args.root).resolve()
    spec_path = Path(args.spec).resolve()
    if not spec_path.is_file():
        print(f"FAIL: OpenAPI spec not found: {spec_path}", file=sys.stderr)
        return 1

    try:
        doc = yaml.safe_load(spec_path.read_text(encoding="utf-8"))
    except Exception as exc:  # noqa: BLE001
        print(f"FAIL: could not parse YAML {spec_path}: {exc}", file=sys.stderr)
        return 1

    errors: list[str] = []
    warnings: list[str] = []

    if not isinstance(doc, dict):
        print("FAIL: OpenAPI root document is not a mapping", file=sys.stderr)
        return 1

    version = str(doc.get("openapi", ""))
    if not version.startswith("3.1"):
        errors.append(f"`openapi` field must start with '3.1', got {version!r}")
    info = doc.get("info")
    if not isinstance(info, dict) or not str(info.get("title", "")).strip() or not str(info.get("version", "")).strip():
        errors.append("`info.title` and `info.version` must be non-empty strings")
    components = doc.get("components")
    if not isinstance(components, dict) or not isinstance(components.get("schemas"), dict):
        warnings.append("`components.schemas` missing or not a mapping")

    missing_refs: list[str] = []
    external_refs: list[str] = []
    walk_refs(doc, "", doc, missing_refs, external_refs)
    if missing_refs:
        errors.append(f"{len(missing_refs)} unresolved local $ref(s):\n  - " + "\n  - ".join(missing_refs[:50]))
    if external_refs:
        errors.append("external (non-#) $ref(s) prevent offline self-contained validation:\n  - " + "\n  - ".join(external_refs[:20]))

    ops, op_errors, op_warnings = collect_openapi_operations(doc)
    errors.extend(op_errors)
    warnings.extend(op_warnings)

    if errors:
        print(f"OpenAPI static validation FAILED ({len(errors)} error group(s)):", file=sys.stderr)
        for e in errors:
            print(f"  ERROR: {e}", file=sys.stderr)
        if warnings:
            print(f"\nWarnings ({len(warnings)}):", file=sys.stderr)
            for w in warnings[:40]:
                print(f"  WARN: {w}", file=sys.stderr)
            if len(warnings) > 40:
                print(f"  ... and {len(warnings) - 40} more warnings", file=sys.stderr)
        return 1

    print(f"OpenAPI static checks OK: version={version}, paths={len(doc.get('paths', {}))}, operations={len(ops)}, all local $refs resolve.")

    if args.skip_router:
        if warnings:
            print(f"Warnings ({len(warnings)}):")
            for w in warnings:
                print(f"  WARN: {w}")
        return 0

    notes: list[str] = []
    routes: list[str] | None = None
    if args.routes_json:
        try:
            routes = parse_routes_payload(json.loads(Path(args.routes_json).read_text(encoding="utf-8")))
        except Exception as exc:  # noqa: BLE001
            print(f"FAIL: could not read --routes-json: {exc}", file=sys.stderr)
            return 1
    else:
        routes, notes = capture_router_routes(root, args.timeout)

    if routes is None:
        print("FAIL: could not capture backend router routes:", file=sys.stderr)
        for n in notes:
            print(n, file=sys.stderr)
        return 1

    # Deduplicate and strip chi Mount wildcard aliases, then collapse mount duplicates.
    route_set = {f"{m} {normalize_route_path(p)}" for m, p in (r.split(" ", 1) for r in routes)}

    infra_ignored = set()
    if not args.include_infra:
        infra_ignored = {r for r in route_set if r in DEFAULT_INFRA_ROUTES}
        route_set -= infra_ignored

    # Map normalized shape+method -> actual templates for clear diff output.
    router_by_shape: dict[tuple[str, str], set[str]] = {}
    for r in route_set:
        m, p = r.split(" ", 1)
        router_by_shape.setdefault((m, shape_of(p)), set()).add(r)

    spec_by_shape: dict[tuple[str, str], set[str]] = {}
    for (m, p) in ops:
        spec_by_shape.setdefault((m, shape_of(p)), set()).add(f"{m} {p}")

    missing_keys = sorted(set(router_by_shape) - set(spec_by_shape))
    extra_keys = sorted(set(spec_by_shape) - set(router_by_shape))

    param_name_mismatches: list[str] = []
    for k in sorted(set(router_by_shape) & set(spec_by_shape)):
        for r_actual in sorted(router_by_shape[k]):
            m, p = r_actual.split(" ", 1)
            for s_tmpl in sorted(spec_by_shape[k]):
                _sm, sp = s_tmpl.split(" ", 1)
                if normalize_route_path(p) != normalize_route_path(sp):
                    param_name_mismatches.append(f"{m}: router `{p}` vs OpenAPI `{sp}` (same shape)")

    if param_name_mismatches:
        warnings.append(
            "path template naming differences (same route shape; router vs OpenAPI):\n  - "
            + "\n  - ".join(param_name_mismatches)
        )

    print(f"\nRouter parity summary: router routes compared={len(route_set)}, OpenAPI operations={len(ops)}")
    if infra_ignored:
        print(f"Non-versioned infra routes excluded from /api/v1 parity diff (pass --include-infra to enforce): {', '.join(sorted(infra_ignored))}")
    else:
        print("Infra routes included in parity check (--include-infra).")

    parity_failed = False
    if missing_keys:
        parity_failed = True
        print(f"\nMISSING in OpenAPI ({len(missing_keys)} route shapes) — implemented in router but undocumented:")
        for k in missing_keys:
            for r in sorted(router_by_shape[k]):
                print(f"  - {r}")
    if extra_keys:
        parity_failed = True
        print(f"\nEXTRA in OpenAPI ({len(extra_keys)} route shapes) — documented in OpenAPI but NOT registered in router:")
        for k in extra_keys:
            for s in sorted(spec_by_shape[k]):
                print(f"  - {s}")
    if param_name_mismatches and args.strict_param_names:
        parity_failed = True

    # Treat missing security fields as warnings by default unless --strict-security.
    sec_warns = [w for w in warnings if "no `security` field" in w]
    other_warns = [w for w in warnings if "no `security` field" not in w]
    if sec_warns:
        if args.strict_security:
            parity_failed = True
            label = "ERRORS"
        else:
            label = "Warnings"
        print(f"\n{label} — missing explicit `security` fields ({len(sec_warns)}; pass --strict-security to fail):")
        for w in sec_warns[:30]:
            print(f"  - {w}")
        if len(sec_warns) > 30:
            print(f"  ... and {len(sec_warns) - 30} more")
    if other_warns:
        print(f"\nOther warnings ({len(other_warns)}):")
        for w in other_warns:
            print(f"  - {w}")

    if parity_failed:
        print("\nRESULT: FAIL (OpenAPI does not match backend router / strict policy)", file=sys.stderr)
        return 1

    print("\nRESULT: PASS (OpenAPI 3.1 valid structure, refs resolve, route parity OK)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
