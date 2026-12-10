"""Warm worker for sbsdtemplate.py — the SBSD static-learn template builder.

Spawning `python sbsdtemplate.py build ...` per learn pays python's startup AND the numpy/scipy import that
sbsdcrossval pulls in (~1.2 s cold) every time, so a first-call static learn ran ~1.7 s for the template step
alone — over the serve target. This process pays that import ONCE at startup, then serves each `build` request
over stdin/stdout, so only the actual template work costs anything after the first call (mirrors the node oracle
worker, jsrun/sbsdworker.js).

Protocol (newline-delimited JSON, one object per line, exactly like sbsdworker.js):
    request :  {"id": <int>, "argv": ["build", "--static", "...", ...]}
    response:  {"id": <int>, "ok": <bool>, "stdout": "<captured>", "stderr": "<captured>", "error": "<msg|empty>"}

argv is the SAME argument list the spawn path passes to `python sbsdtemplate.py`. The build writes its result to
the --out file given in argv, exactly as the spawn does, so the Go caller reads that file unchanged; stdout/stderr
are captured and returned only for diagnostics (a build with --out prints nothing to stdout). The Go side
(sbsd_pyworker.go) falls back to a per-request spawn on any worker failure, so this is a pure speed path and never
the only way a build can run — byte-identical output, graceful degradation.
"""
import sys, os, io, json, contextlib, traceback

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import sbsdtemplate  # noqa: E402  (pays the numpy/scipy import now, once)


def _handle(req):
    argv = req.get('argv') or []
    out, err = io.StringIO(), io.StringIO()
    try:
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            sbsdtemplate.main(argv)
        return {'id': req.get('id'), 'ok': True, 'stdout': out.getvalue(), 'stderr': err.getvalue(), 'error': ''}
    except SystemExit as e:
        # argparse / cmd_build raise SystemExit (e.g. "no donor build ..."); a spawn would exit non-zero the same way.
        code = e.code
        ok = (code is None or code == 0)
        msg = '' if ok else (str(code) if not isinstance(code, int) else ('exit %d' % code))
        return {'id': req.get('id'), 'ok': ok, 'stdout': out.getvalue(), 'stderr': err.getvalue(), 'error': msg}
    except BaseException as e:  # noqa: BLE001 — report, never let the loop die on one bad build
        return {'id': req.get('id'), 'ok': False, 'stdout': out.getvalue(),
                'stderr': err.getvalue() + traceback.format_exc(), 'error': '%s: %s' % (type(e).__name__, e)}


def main():
    real_stdout = sys.stdout
    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        try:
            req = json.loads(line)
        except Exception as e:  # noqa: BLE001
            real_stdout.write(json.dumps({'id': None, 'ok': False, 'error': 'bad request: %s' % e}) + '\n')
            real_stdout.flush()
            continue
        resp = _handle(req)
        real_stdout.write(json.dumps(resp, ensure_ascii=False) + '\n')
        real_stdout.flush()


if __name__ == '__main__':
    main()
