import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { buildTargetManifest, parseBuildArgs, sidecarBinaryName } from './build-proxy-host-plugin.mjs'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(__dirname, '..')

test('sidecarBinaryName adapts executable suffix per target OS', () => {
  assert.equal(sidecarBinaryName('windows'), 'reims-proxy-host.exe')
  assert.equal(sidecarBinaryName('linux'), 'reims-proxy-host')
  assert.equal(sidecarBinaryName('darwin'), 'reims-proxy-host')
})

test('buildTargetManifest updates entry.sidecar cleanly from canonical plugin.json', () => {
  const raw = fs.readFileSync(path.join(repoRoot, 'plugins', 'proxy-host', 'plugin.json'), 'utf8')
  const linuxManifest = JSON.parse(buildTargetManifest(raw, 'linux'))
  assert.equal(linuxManifest.id, 'reims.proxy.host')
  assert.equal(linuxManifest.entry.sidecar, 'bin/reims-proxy-host')
  assert.equal(linuxManifest.entry.panelDir, 'panel')
  assert.equal(linuxManifest.provides[0].service, 'network.proxy.provider')

  const winManifest = JSON.parse(buildTargetManifest(raw, 'windows'))
  assert.equal(winManifest.entry.sidecar, 'bin/reims-proxy-host.exe')
})

test('parseBuildArgs parses flags and rejects unknown arguments', () => {
  const parsed = parseBuildArgs(['--stage-only', '--goos', 'linux', '--goarch', 'amd64', '--out', 'custom.zip'])
  assert.equal(parsed.stageOnly, true)
  assert.equal(parsed.goos, 'linux')
  assert.equal(parsed.goarch, 'amd64')
  assert.equal(parsed.outZip, 'custom.zip')
  assert.throws(() => parseBuildArgs(['--unknown-flag']))
})
