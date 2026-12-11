import test from 'node:test'
import assert from 'node:assert/strict'
import { loadTestModule } from './load-test-module.mjs'

const mod = await loadTestModule(`
  export * from './components/proxy/proxyRegion'
  export * from './components/proxy/proxyRoute'
`)

test('detectNodeRegion and groupNodesByRegion classify and flag restricted regions', () => {
  const hk = mod.detectNodeRegion('HKG 01 Hong Kong IPLC')
  assert.equal(hk.country, 'HK')
  assert.equal(hk.highRisk, true)

  const us = mod.detectNodeRegion('US Los Angeles Residential')
  assert.equal(us.country, 'US')
  assert.equal(us.highRisk, false)

  assert.equal(mod.regionLabel('JP', 'zh-CN'), '日本')
  assert.equal(mod.regionLabel('JP', 'en-US'), 'Japan')

  const nodes = mod.flattenNodes([
    {
      id: 'src1',
      name: 'Airport',
      remote: true,
      host: 'example.com',
      interval_hours: 24,
      updated_at: '',
      nodes: [
        { id: 'n1', name: '香港 IEPL 01', type: 'trojan', country: '', high_risk: false },
        { id: 'n2', name: 'Tokyo 01', type: 'vless', country: '', high_risk: false },
      ],
    },
  ])
  const groups = mod.groupNodesByRegion(nodes, 'en-US')
  assert.deepEqual(groups.map((g) => g.region), ['JP', 'HK'])
  assert.equal(groups[1].highRisk, true)
})

test('proxyRoute helpers build, validate, reorder, and format routes', () => {
  const exit = mod.nodeHop('n2')
  const transit = mod.sourceRelayHop('src1', 'fallback')
  const custom = mod.customRelayHop(['n1', 'n2'], 'url-test')
  assert.equal(mod.isRelayHop(transit), true)
  assert.equal(mod.isRelayHop(exit), false)
  assert.equal(mod.hopRelayMode(custom), 'custom')
  assert.equal(mod.normalizeRelayStrategy('url-test'), 'url-test')
  assert.equal(mod.hopKey(transit), 'source:fallback:src1')

  const cloned = mod.cloneHops([transit, exit])
  assert.equal(mod.hopsEqual([transit, exit], cloned), true)

  const toggled = mod.toggleRelayCandidate(['n1'], 'n2')
  assert.deepEqual(toggled, ['n1', 'n2'])
  assert.deepEqual(mod.moveRelayCandidate(toggled, 'n2', -1), ['n2', 'n1'])
  assert.deepEqual(mod.setRelayCandidates(['n1'], ['n1', 'n2', 'n3'], true), ['n1', 'n2', 'n3'])

  const swapped = mod.swapTwoHopRoute([mod.nodeHop('n1'), mod.nodeHop('n2')])
  assert.deepEqual(mod.serializeRouteHops(swapped), [{ node_id: 'n2' }, { node_id: 'n1' }])

  const directExit = mod.nodeHop('n1', true)
  assert.deepEqual(directExit, { node_id: 'n1', direct: true })
  assert.deepEqual(mod.serializeRouteHops([mod.nodeHop('n1')]), [{ node_id: 'n1', direct: true }])
  assert.equal(
    mod.validateRouteHops([directExit], {
      findNode: () => ({ relay_required: true }),
      sourceCount: () => 0,
      isZh: false,
    }),
    '',
  )

  const errMsg = mod.validateRouteHops([transit], {
    findNode: () => ({}),
    sourceCount: () => 2,
    isZh: false,
  })
  assert.match(errMsg, /single node/i)

  assert.equal(mod.isLocalListenerHost('127.0.0.1'), true)
  assert.equal(mod.isLocalListenerHost('localhost'), true)
  assert.equal(mod.isLocalListenerHost('203.0.113.10'), false)

  const usage = mod.formatSubscriptionUsage('upload=1073741824; download=2147483648; total=10737418240; expire=1767225600', false)
  assert.match(usage, /3\.0 GB \/ 10 GB used/)
})
