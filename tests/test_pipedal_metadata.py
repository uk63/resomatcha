"""Verify LV2 metadata and PiPedal UI declarations (requires rdflib)."""
from pathlib import Path
import sys
from rdflib import Graph, Namespace, Literal, RDF, RDFS, URIRef

root = Path(__file__).resolve().parents[1]
DOAP = Namespace('http://usefulinc.com/ns/doap#')
LV2 = Namespace('http://lv2plug.in/ns/lv2core#')
UI = Namespace('http://github.com/rerdavies/pipedal/ui#')
PATCH = Namespace('http://lv2plug.in/ns/ext/patch#')
ATOM = Namespace('http://lv2plug.in/ns/ext/atom#')
STATE = Namespace('http://lv2plug.in/ns/ext/state#')
PG = Namespace('http://lv2plug.in/ns/ext/port-groups#')
RESOMATCHA = Namespace('urn:resomatcha:')

source = root / 'bundle/plugin.ttl'
if __name__ == '__main__' and len(sys.argv) == 2:
    assert Path(sys.argv[1]).read_bytes() == source.read_bytes(), 'stale plugin.ttl in build'
g = Graph().parse(source, format='turtle')
plugin = RESOMATCHA.lv2

expected_ports = [
    'input',
    'output',
    'control',
    'notify',
    'enabled',
    'weight',
    'gain',
    'mix_mode',
    'algorithm',
    'gain_mode',
    'max_correction',
    'gain_safety',
    'regularized_matching',
    'regularization_floor',
    'confidence_matching',
    'equal_positions',
    'latency',
    'status',
    'ir_length',
    'safety_trim',
    'morph_applied',
]
assert len(list(g.objects(plugin, LV2.port))) == len(expected_ports)
ports = {int(g.value(p, LV2['index'])): str(g.value(p, LV2.symbol)) for p in g.objects(plugin, LV2.port)}
assert sorted(ports) == list(range(len(expected_ports)))
assert [ports[i] for i in range(len(expected_ports))] == expected_ports
assert set(g.objects(plugin, DOAP.license)) == {URIRef('https://opensource.org/licenses/MIT')}
assert set(g.objects(plugin, DOAP.name)) == {Literal('ResoMatcha')}
assert set(g.objects(plugin, LV2.minorVersion)) == {Literal(26)}
assert set(g.objects(plugin, LV2.microVersion)) == {Literal(0)}

ui = g.value(plugin, UI.ui)
files = list(g.objects(ui, UI.fileProperties))
assert len(files) == 2
assert all(isinstance(f, URIRef) for f in files), 'fileProperties must use named URIs so lilv/sord ordering is deterministic'
assert set(files) == {RESOMATCHA.uiFile0Source, RESOMATCHA.uiFile1Target}
assert (RESOMATCHA.pgMain, RDF.type, PG.InputGroup) in g
assert (RESOMATCHA.pgMain, RDF.type, PG.Group) in g
assert set(g.objects(RESOMATCHA.pgMain, LV2.symbol)) == {Literal('main')}
assert set(g.objects(RESOMATCHA.pgMain, LV2.name)) == {Literal('')}

# PiPedal inserts grouped controls by index. RDF enumeration order is immaterial.
weight, = (p for p in g.objects(plugin, LV2.port) if (p, LV2.symbol, Literal('weight')) in g)
plot, = g.objects(ui, UI.frequencyPlot)
layout = [(RESOMATCHA.uiFile0Source, 0), (RESOMATCHA.uiFile1Target, 1), (weight, 5), (plot, 6)]
assert set(g.subjects(PG.group, RESOMATCHA.pgMain)) == {node for node, _ in layout}
for node, index in layout:
    assert set(g.objects(node, PG.group)) == {RESOMATCHA.pgMain}, f'wrong group for {node}'
    assert set(g.objects(node, LV2['index'])) == {Literal(index)}, f'wrong index for {node}'
assert (weight, RDF.type, LV2.ControlPort) in g
assert (weight, RDF.type, LV2.InputPort) in g
for f, prop in [(RESOMATCHA.uiFile0Source, RESOMATCHA.sourceProfile), (RESOMATCHA.uiFile1Target, RESOMATCHA.targetProfile)]:
    assert set(g.objects(f, UI.patchProperty)) == {prop}
    assert (plugin, PATCH.writable, prop) in g
    assert g.value(f, UI.directory) == Literal('ResoMatcha')
    assert {str(g.value(t, UI.fileExtension)) for t in g.objects(f, UI.fileTypes)} == {'.txt', '.gtprofile'}
    assert (g.value(f, UI.patchProperty), RDFS.range, ATOM.Path) in g

assert (RESOMATCHA.captureName, RDF.type, LV2.Parameter) not in g
assert (plugin, PATCH.writable, RESOMATCHA.captureName) not in g
assert (plugin, PATCH.readable, RESOMATCHA.captureName) not in g

assert (plugin, LV2.requiredFeature, STATE.mapPath) in g
assert (plugin, LV2.optionalFeature, STATE.freePath) in g
assert (plugin, LV2.extensionData, STATE.interface) in g

assert set(g.objects(plot, UI.patchProperty)) == {RESOMATCHA.frequencyResponse}
assert int(g.value(plot, UI.xLeft)) == 20
assert int(g.value(plot, UI.xRight)) == 20000

print('PiPedal metadata PASS: Source > Target > Weight > Plot, 21 ports, LV2 version 26.0, state:mapPath/freePath, both file extensions, 20Hz-20kHz plot')
