import sys,tempfile,pathlib
sys.path.insert(0,str(pathlib.Path(__file__).resolve().parents[1]/'tools'))
from qualify import REQUIRED_TESTS,verify_inventory,verify_junit

def reject(f):
    try:f()
    except ValueError:return
    raise AssertionError('expected rejection')

names=REQUIRED_TESTS;tests=[{'name':n,'properties':[]} for n in sorted(names)]
assert verify_inventory(tests)==names
required = (
    'library_cli', 'library_cli_compat', 'audio_ctl', 'studio_install',
    'xt_roundtrip', 'reference_xt_mix', 'package_validation',
    'numeric_validation', 'xt_bass_validation',
    'morph_response_validation', 'regularized_response_validation',
)
for missing in required:
    assert missing in names
    reject(lambda:verify_inventory([t for t in tests if t['name'] != missing]))
expanded = verify_inventory(tests + [{'name':'additional_test'}])
assert expanded == names | {'additional_test'}
reject(lambda:verify_inventory(tests[:-1]))
reject(lambda:verify_inventory(tests+[tests[0]]))
reject(lambda:verify_inventory(tests[:-1]+[dict(tests[-1],properties=[{'name':'DISABLED','value':True}])]))
with tempfile.TemporaryDirectory() as d:
    p=pathlib.Path(d)/'ctest.xml'
    cases=[f'<testcase name="{n}" status="run"/>' for n in sorted(names)]
    def write(c):p.write_text('<testsuite>'+''.join(c)+'</testsuite>')
    write(cases);assert verify_junit(p,names)==len(names)
    write(cases + ['<testcase name="additional_test" status="run"/>'])
    assert verify_junit(p,expanded) == len(expanded)
    for missing in required:
        write([case for case in cases if f'name="{missing}"' not in case])
        reject(lambda:verify_junit(p,names))
        reject(lambda:verify_junit(p,names - {missing}))
    for bad in [cases[:-1],cases+[cases[0]],cases[:-1]+[cases[-1].replace('/>','><skipped/></testcase>')],cases[:-1]+[cases[-1].replace('status="run"','status="notrun"')],cases[:-1]+[cases[-1].replace('/>','><failure/></testcase>')]]:
        write(bad);reject(lambda:verify_junit(p,names))
print('qualification execution validation PASS')
