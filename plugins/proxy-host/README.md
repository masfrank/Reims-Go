# Reims-Go External Proxy Host Plugin (`reims.proxy.host`)

Optional L3 Sidecar plugin for Reims-Go that imports proxy subscriptions, allocates an isolated loopback SOCKS5 port (`127.0.0.1:17891-17990`) per virtual machine, and supervises a user-supplied external proxy core (`mihomo` or `sing-box`) in an isolated process tree.

## Architecture & License Isolation

- **Zero bundled third-party binaries or GPL/AGPL code**: Reims-Go remains Apache-2.0. You download and provide your own `mihomo` or `sing-box` binary locally and point the plugin to its executable path.
- **Standalone L3 Sidecar**: Runs via `reims-proxy-host` under Reims-Go's Windows Job Object + JSON-RPC 2.0 `pluginApi 1.3.0` contract.
- **Clean fallback boundary**: When this plugin is not installed/enabled, or when a VM is not bound to a hosted node (or has explicit per-VM proxy override enabled), Reims-Go's built-in direct `builtin.network.proxy` works identically to default.

## Build, Stage & Install

Package into an installable `.zip` under `.debug/runs/proxy-host-plugin/`:

```powershell
node scripts/build-proxy-host-plugin.mjs
```

Or stage in developer link mode without creating a `.zip`:

```powershell
node scripts/build-proxy-host-plugin.mjs --stage-only
reims-go plugin link .debug/runs/proxy-host-plugin/stage
reims-go plugin enable --approve-high-risk reims.proxy.host
```

## CLI Quick Reference

```powershell
reims-go plugin run reims.proxy.host configure core_path="C:\tools\mihomo.exe" core_type=auto
reims-go plugin run reims.proxy.host import_subscription name=Feed url="https://example.com/sub"
reims-go plugin run reims.proxy.host list_nodes exclude_high_risk=true
reims-go plugin run reims.proxy.host assign_vm vm=macOS-1 node_id=n-123456
reims-go plugin run reims.proxy.host status
```
