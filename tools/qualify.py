#!/usr/bin/env python3
"""Collect local automated qualification evidence; never declares a stable release."""
import argparse
import os
import tarfile
import csv
import hashlib
import json
import math
from pathlib import Path
import platform
import subprocess
import sys
import xml.etree.ElementTree as ET
from datetime import datetime, timezone

sys.path.insert(0, str(Path(__file__).resolve().parent))
import package as pkg_mod


REQUIRED_TESTS = set(
    'mock_host pipedal_state pipedal_metadata convolution threaded_host native_capture '
    'spectral_morph statistics profile_cache prepared_cache positional_quality '
    'regularized_matching noise_capture missing_frequency_support dsp_correctness '
    'instrument_capture host_switch_timing_smoke profile_digest '
    'studio_recovery library_cli library_cli_compat library_integrity library_interop '
    'capture_metadata gtp3_interop gtp4_interop short_band_interop statistics_interop '
    'missing_bins_interop xt_roundtrip reference_xt_mix '
    'cli_help cli_gain_safety ir_output_integrity wav_capture_cli check_note_cli '
    'cli_completion audio_ctl studio_install studio_api live_capture_api '
    'qualification_validation live_acceptance package_validation '
    'numeric_validation xt_bass_validation morph_response_validation regularized_response_validation'
    .split()
)

def verify_inventory(tests):
    names=[t['name'] for t in tests]
    if len(names)!=len(set(names)) or not REQUIRED_TESTS.issubset(names):raise ValueError('incomplete or duplicate test inventory')
    for t in tests:
        if any(p['name']=='DISABLED' and p['value'] is True for p in t.get('properties',[])):raise ValueError('disabled test: '+t['name'])
    return set(names)

def verify_junit(path,names):
    root=ET.parse(path).getroot();cases=list(root.iter('testcase'))
    actual=[c.get('name') for c in cases]
    if not REQUIRED_TESTS.issubset(actual) or len(actual)!=len(set(actual)) or set(actual)!=names:raise ValueError('incomplete or duplicate CTest execution')
    for c in cases:
        if c.get('status')!='run' or any(c.find(k) is not None for k in ('skipped','failure','error')):
            raise ValueError('test did not pass: '+str(c.get('name')))
    return len(cases)

def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--build', type=Path, default=Path('build'))
    p.add_argument('--output', required=True, type=Path, help='new evidence directory')
    p.add_argument('--blocks', type=int, default=3000)
    p.add_argument('--extended-blocks', type=int, default=30000)
    p.add_argument('--jobs', type=int, default=2)
    p.add_argument('--switches', type=int, default=24, help='IR switches per host block size')
    p.add_argument('--allow-preview-abi', action='store_true', help='collect development-build evidence only')
    p.add_argument('--repeat', type=int, default=1, help='total extended runs (1..20)')
    p.add_argument('--archive', action='store_true', help='save a sibling .tar.gz including failed results')
    p.add_argument('--worker-dir', type=Path, help='existing parent directory for large Worker fixtures')
    p.add_argument('--deb-dir', type=Path, help='optional directory of .deb packages to bind and verify against this build')
    a = p.parse_args()
    if a.worker_dir and not a.worker_dir.is_dir():
        p.error('worker directory must exist')
    if not 1 <= a.repeat <= 20:
        p.error('invalid repeat count')
    if not 100 <= a.blocks <= a.extended_blocks <= 100000 or not 1 <= a.jobs <= 16 or not 4 <= a.switches <= 1000:
        p.error('invalid blocks, jobs or switches')
    build, out = a.build.resolve(), a.output.resolve()
    if not (build / 'CMakeCache.txt').is_file():
        p.error('configure and build with CMake first')
    archive = Path(str(out) + '.tar.gz')
    if a.archive and archive.exists():
        p.error('archive already exists')
    out.mkdir(parents=True, exist_ok=False)
    cache = (build / 'CMakeCache.txt').read_text()
    sdk = 'RESOMATCHA_REQUIRE_LV2_SDK:BOOL=ON' in cache.splitlines()
    release = 'CMAKE_BUILD_TYPE:STRING=Release' in cache.splitlines()
    full_validation = 'RESOMATCHA_FULL_VALIDATION:BOOL=ON' in cache.splitlines()
    src_files = pkg_mod.source()
    report = {'version': '1.0.0', 'extended_runs': a.repeat, 'utc': datetime.now(timezone.utc).isoformat(), 'platform': platform.platform(),
              'machine': platform.machine(), 'python': platform.python_version(),
              'source_sha256': pkg_mod.source_digest(src_files),
              'source_files': len(src_files),
              'sdk_required_configuration': sdk, 'release_configuration': release,
              'full_validation_configuration': full_validation,
              'build': str(build), 'steps': {}, 'manual_gates': {k: 'NOT_TESTED' for k in
              ('PiPedal operation/state', 'real DI guitar/bass', 'NAM coexistence/XRuns', 'actual long-duration realtime load', 'host restart/rollback')}}
    for path in ('/proc/meminfo', '/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor', '/sys/class/thermal/thermal_zone0/temp'):
        try:
            (out / Path(path).name).write_text(Path(path).read_text())
        except OSError:
            pass
    try:
        # Do not collect Raspberry Pi serial numbers or other unique CPU identifiers.
        keys = {'model name', 'Hardware', 'Features', 'flags', 'CPU architecture'}
        lines = [line for line in Path('/proc/cpuinfo').read_text().splitlines() if line.split(':',1)[0].strip() in keys]
        (out / 'cpuinfo.txt').write_text('\n'.join(dict.fromkeys(lines))+'\n')
    except OSError:
        pass
    def snapshot(label):
        readings = {'utc': datetime.now(timezone.utc).isoformat()}
        for pattern in ('thermal/thermal_zone*/temp', 'cpu/cpufreq/policy*/scaling_cur_freq',
                        'cpu/cpufreq/policy*/scaling_governor', 'cpu/cpufreq/policy*/scaling_max_freq'):
            root = Path('/sys/class') if pattern.startswith('thermal') else Path('/sys/devices/system')
            for sensor in root.glob(pattern):
                try:
                    readings[str(sensor)] = sensor.read_text().strip()
                except OSError:
                    pass
        (out / (label + '.json')).write_text(json.dumps(readings, indent=2))
    def run(name, cmd, timeout=900, worker=False):
        log = out / (name + '.log')
        with log.open('wb') as f:
            try:
                env = os.environ.copy()
                env.pop('RESOMATCHA_WORKER_TIMING', None)
                env.pop('RESOMATCHA_WORKER_DIR', None)
                if name == 'worker_large' and a.worker_dir:
                    env['RESOMATCHA_WORKER_DIR'] = str(a.worker_dir.resolve())
                if worker:
                    env['RESOMATCHA_WORKER_TIMING'] = '1'
                with (out / (name + '.stderr')).open('wb') as errors:
                    r = subprocess.run([str(v) for v in cmd], cwd=build, stdout=f, env=env,
                                       stderr=errors if worker else subprocess.STDOUT, timeout=timeout)
                status = 'PASS' if r.returncode == 0 else 'FAIL'
            except (OSError, subprocess.TimeoutExpired) as e:
                f.write(str(e).encode()); status = 'FAIL'
        report['steps'][name] = status
        return status == 'PASS'
    # CTest can otherwise return success on a build with zero tests.
    names=set()
    if run('test_inventory', ['ctest', '--show-only=json-v1']):
        try:
            names=verify_inventory(json.loads((out / 'test_inventory.log').read_text())['tests'])
        except (ValueError, KeyError, TypeError):
            report['steps']['test_inventory'] = 'FAIL'
    # JUnit requires CTest >=3.21. Exit code alone does not prove tests ran.
    junit=out/'ctest.xml'
    if run('ctest', ['ctest', '--output-on-failure', '--output-junit', junit, '-j', str(a.jobs)]):
        try:
            if not names:raise ValueError('missing inventory')
            report['executed_tests']=verify_junit(junit,names)
            report['steps']['ctest_execution']='PASS'
        except (ValueError, OSError, ET.ParseError):
            report['steps']['ctest_execution']='FAIL'
    src = Path(__file__).resolve().parents[1]
    run('lilv', [sys.executable, src / 'tests/test_lilv.py', build / 'ResoMatcha.lv2'])
    run('metadata', [sys.executable, src / 'tests/test_pipedal_metadata.py'])
    report['steps']['bundle_metadata'] = 'PASS' if all((build / 'ResoMatcha.lv2' / n).is_file() and (build / 'ResoMatcha.lv2' / n).read_bytes() == (src / 'bundle' / n).read_bytes() for n in ('manifest.ttl','plugin.ttl')) else 'FAIL'
    def timing_summary(rows, scope):
        for row in rows:
            if not all(math.isfinite(float(v)) for k, v in row.items() if k != 'phase'):
                raise ValueError('nonfinite timing data')
            count, misses, cpu, wall_only = (int(row[k]) for k in ('blocks','over_budget','cpu_over_budget','wall_only_over_budget'))
            if count <= 0 or not (0 <= misses <= count and 0 <= cpu <= count and 0 <= wall_only <= misses and misses-wall_only <= cpu):
                raise ValueError('bad deadline counts')
            budget = 1e6*int(row['frames'])/int(row['rate'])
            if not math.isclose(float(row['budget_us']), budget, rel_tol=1e-8):
                raise ValueError('bad deadline budget')
            for prefix in ('', 'cpu_'):
                mean, p99, p999, maximum = (float(row[prefix+k]) for k in ('mean_us','p99_us','p999_us','max_us'))
                if not (0 <= mean <= maximum and 0 <= p99 <= p999 <= maximum):
                    raise ValueError('bad timing statistics')
        return {'conditions': len(rows), 'blocks': sum(int(row['blocks']) for row in rows),
                'over_budget': sum(int(row['over_budget']) for row in rows),
                'cpu_over_budget': sum(int(row['cpu_over_budget']) for row in rows),
                'wall_only_over_budget': sum(int(row['wall_only_over_budget']) for row in rows),
                'worst_budget_ratio': max(float(row['max_us'])/float(row['budget_us']) for row in rows),
                'scope': scope}
    def run_rt(name, blocks, key):
      snapshot(name + '_before')
      ok = run(name, [build / 'resomatcha-qualification-rt', blocks, out / (name + '_events.csv')])
      snapshot(name + '_after')
      if ok:
        try:
            rows = list(csv.DictReader((out / (name+'.log')).open()))
            expected = {(r, f, t, b) for r in (44100,48000) for f in (32,64,128) for t in (512,8192) for b in (1,2)}
            actual = {tuple(int(row[k]) for k in ('rate','frames','taps','banks')) for row in rows}
            if actual != expected or len(rows) != len(expected): raise ValueError('incomplete RT matrix')
            for row in rows:
                if int(row['blocks']) != blocks or int(row['fft_blocks']) + int(row['nonfft_blocks']) != blocks: raise ValueError('bad sample count')
            report[key] = timing_summary(rows, 'unpaced standalone convolution; thread CPU timing includes clock overhead')
            (out / (name+'.csv')).write_bytes((out / (name+'.log')).read_bytes())
            report['steps'][name+'_deadline'] = 'PASS' if report[key]['over_budget'] == 0 else 'FAIL'
        except (ValueError, KeyError, TypeError, ZeroDivisionError):
            report['steps'][name] = 'FAIL'
    run_rt('rt', a.blocks, 'benchmark')
    run_rt('rt_extended', a.extended_blocks, 'extended_benchmark')
    for number in range(2, a.repeat + 1):
        run_rt(f'rt_extended_{number}', a.extended_blocks, f'extended_benchmark_{number}')
    run('worker_large', [build / 'resomatcha-prepared-cache-test'], worker=True)
    if run('host_rt', [build / 'resomatcha-qualification-host', build / 'ResoMatcha.lv2/resomatcha.so', a.switches], worker=True):
        try:
            rows = list(csv.DictReader((out / 'host_rt.log').open()))
            expected = {(48000,f,8192,p) for f in (32,64,128) for p in ('request','adoption','fade','steady')}
            actual = {(int(row['rate']), int(row['frames']), int(row['taps']), row['phase']) for row in rows}
            if actual != expected or len(rows) != len(expected): raise ValueError('incomplete host RT matrix')
            for row in rows:
                frames = int(row['frames'])
                phase = row['phase']
                count = {'request': a.switches, 'adoption': a.switches,
                         'fade': a.switches*((960+frames-1)//frames-1),
                         'steady': sum(300+i%4 for i in range(a.switches))}[phase]
                if int(row['blocks']) != count: raise ValueError('bad host sample count')
            report['host_benchmark'] = timing_summary(rows, 'unpaced actual LV2 run; worker executed outside measured callbacks; Reference 48 kHz only')
            (out / 'host_rt.csv').write_bytes((out / 'host_rt.log').read_bytes())
            report['steps']['host_rt_deadline'] = 'PASS' if report['host_benchmark']['over_budget'] == 0 else 'FAIL'
        except (ValueError, KeyError, TypeError, ZeroDivisionError):
            report['steps']['host_rt'] = 'FAIL'
    report['timing_sha256'] = {
        path.name: hashlib.sha256(path.read_bytes()).hexdigest()
        for path in out.glob('*.csv')
    }
    report['sha256'] = {}
    report['elf_alloc_sha256'] = {}
    for path in [build / 'ResoMatcha.lv2' / n for n in ('resomatcha.so','manifest.ttl','plugin.ttl')]+[build / n for n in ('resomatcha','resomatcha-dsp','resomatcha-studio','resomatcha-qualification-rt','resomatcha-qualification-host')]:
        rel = str(path.relative_to(build))
        if path.is_file():
            raw = path.read_bytes()
            report['sha256'][rel] = hashlib.sha256(raw).hexdigest()
            if rel in pkg_mod.QUAL_TO_DEB_ELF:
                try:
                    report['elf_alloc_sha256'][rel] = pkg_mod.elf_alloc_digest(raw)
                except ValueError:
                    report['steps']['artifacts'] = 'FAIL'
        else:
            report['steps']['artifacts'] = 'FAIL'
    if a.deb_dir:
        deb_dir = a.deb_dir.resolve()
        deb_sha = {}
        deb_elf_sha = {}
        deb_ok = True
        deb_to_qual = {v: k for k, v in pkg_mod.QUAL_TO_DEB_ELF.items()}
        for pkg_name in sorted(pkg_mod.DEB_EXPECTED_FILES):
            matches = sorted(deb_dir.glob(f'{pkg_name}_*.deb'))
            if len(matches) != 1:
                deb_ok = False
                continue
            deb_path = matches[0]
            deb_sha[deb_path.name] = hashlib.sha256(deb_path.read_bytes()).hexdigest()
            try:
                _, _, members = pkg_mod.parse_deb(deb_path)
            except ValueError:
                deb_ok = False
                continue
            for mrel, (_, payload) in members.items():
                if mrel in deb_to_qual:
                    qkey = deb_to_qual[mrel]
                    raw_h = hashlib.sha256(payload).hexdigest()
                    try:
                        alloc_h = pkg_mod.elf_alloc_digest(payload)
                    except ValueError:
                        deb_ok = False
                        continue
                    if raw_h != report['sha256'].get(qkey) and alloc_h != report['elf_alloc_sha256'].get(qkey):
                        deb_ok = False
                    deb_elf_sha[mrel] = raw_h
        if set(deb_elf_sha.keys()) != set(deb_to_qual.keys()):
            deb_ok = False
        report['deb_sha256'] = deb_sha
        report['deb_elf_sha256'] = deb_elf_sha
        report['steps']['deb_binding'] = 'PASS' if deb_ok else 'FAIL'
    passed = all(v == 'PASS' for v in report['steps'].values()) and release and full_validation and (sdk or a.allow_preview_abi)
    report['automated_result'] = ('PASS' if sdk else 'PREVIEW_PASS') if passed else 'FAIL'
    report['release_result'] = 'NOT_QUALIFIED'
    (out / 'report.json').write_text(json.dumps(report, indent=2)+'\n')
    if a.archive:
        with tarfile.open(archive, 'x:gz') as tar:
            tar.add(out, arcname='qualification')
        print(archive)
    print(f"{report['automated_result']}; release NOT_QUALIFIED; evidence: {out}")
    return 0 if passed else 1


if __name__ == '__main__':
    sys.exit(main())
