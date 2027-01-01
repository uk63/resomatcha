import ctypes as c, pathlib, sys
L = c.CDLL('liblilv-0.dylib' if sys.platform == 'darwin' else 'liblilv-0.so.0')
P = c.c_void_p
for name, args, ret in [
    ('lilv_world_new', [], P),
    ('lilv_new_file_uri', [P, c.c_char_p, c.c_char_p], P),
    ('lilv_world_load_bundle', [P, P], None),
    ('lilv_world_get_all_plugins', [P], P),
    ('lilv_new_uri', [P, c.c_char_p], P),
    ('lilv_plugins_get_by_uri', [P, P], P),
    ('lilv_plugin_get_num_ports', [P], c.c_uint32),
    ('lilv_plugin_get_value', [P, P], P),
    ('lilv_nodes_size', [P], c.c_uint),
    ('lilv_nodes_get_first', [P], P),
    ('lilv_node_as_uri', [P], c.c_char_p),
    ('lilv_nodes_free', [P], None),
    ('lilv_node_free', [P], None),
    ('lilv_world_free', [P], None),
]:
    f = getattr(L, name)
    f.argtypes = args
    f.restype = ret
w = L.lilv_world_new()
b = L.lilv_new_file_uri(w, None, (str((pathlib.Path(sys.argv[1]) if len(sys.argv) > 1 else pathlib.Path(__file__).resolve().parents[1] / 'build/ResoMatcha.lv2').resolve()) + '/').encode())
L.lilv_world_load_bundle(w, b)
u = L.lilv_new_uri(w, b'urn:resomatcha:lv2')
p = L.lilv_plugins_get_by_uri(L.lilv_world_get_all_plugins(w), u)
assert p
assert L.lilv_plugin_get_num_ports(p) == 21
predicate = L.lilv_new_uri(w, b'http://usefulinc.com/ns/doap#license')
licenses = L.lilv_plugin_get_value(p, predicate)
assert licenses and L.lilv_nodes_size(licenses) == 1
assert L.lilv_node_as_uri(L.lilv_nodes_get_first(licenses)) == b'https://opensource.org/licenses/MIT'
L.lilv_nodes_free(licenses)
L.lilv_node_free(predicate)
print('Lilv discovery PASS, 21 ports, MIT license')
L.lilv_node_free(u)
L.lilv_node_free(b)
L.lilv_world_free(w)
