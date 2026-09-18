# wred (vendored)

`wred` is the headless-client sidecar from
[proofofbots/web-re-toolkit](https://github.com/proofofbots/web-re-toolkit) (MIT, see `LICENSE`).
It mounts Akamai's own sensor script in a sandboxed V8 realm with a native browser surface.
`POST /sensor-sandbox` uses it to solve a script version's constants (`ver`, `key`, `din`, `dvc`,
`ajr` format) when static extraction cannot read them. gofast still builds the sensor itself.

| | |
|---|---|
| Release | `v3.1.1` |
| Asset | `wred-x86_64-pc-windows-msvc` |
| SHA-256 | `03f5c34a47dc455615f50e5093e6f23895f4c5225bc2706eaad7d5b3d9d859bb` |
| Protocol description | `describe.json` (from the same release) |

The 61 MB binary is **not committed** (`wred.exe` is gitignored). Install it with:

```powershell
.\third_party\wred\fetch.ps1                            # download the pinned release
.\third_party\wred\fetch.ps1 -From D:\wre-bin\wred.exe  # or copy an existing one
```

Both verify the checksum against `SHA256SUMS`.

gofast looks for the binary in this order: `GOFAST_WRED`, then `third_party/wred/wred.exe` next to
the gofast executable, then the same path under the working directory, then `D:/wre-bin/wred.exe`.

Building from the Rust source needs MSVC plus the Windows SDK, which this machine lacks, so the
release binary is used. The upstream `wre` CLI (for `wre sandbox capture` profiles) is not vendored.
