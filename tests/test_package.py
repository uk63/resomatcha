"""Negative controls for source packaging, repeated timing evidence, and Debian release verification."""
import gzip
import io
import json
import os
import struct
import sys
import tarfile
import tempfile
import unittest
import zipfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'tools'))
import package
from generate_examples import examples


def _ar_member(name: str, data: bytes) -> bytes:
    header = f'{name:<16}{0:<12}{0:<6}{0:<6}{"100644":<8}{len(data):<10}`\n'.encode('ascii')
    pad = b'\n' if len(data) % 2 == 1 else b''
    return header + data + pad


def _tar_gz_bytes(entries: list[tuple[str, int, bytes]]) -> bytes:
    buf = io.BytesIO()
    with gzip.GzipFile(fileobj=buf, mode='wb', mtime=0) as gz, tarfile.open(fileobj=gz, mode='w') as tar:
        for name, mode, data in entries:
            info = tarfile.TarInfo(name)
            info.size = len(data)
            info.mode = mode
            tar.addfile(info, io.BytesIO(data))
    return buf.getvalue()


def _make_deb(path: Path, control_text: str, data_entries: list[tuple[str, int, bytes]],
              conffiles: str | None = None) -> bytes:
    ctrl_entries = [('./control', 0o644, control_text.encode('utf-8'))]
    if conffiles is not None:
        ctrl_entries.append(('./conffiles', 0o644, conffiles.encode('utf-8')))
    ctrl_tar = _tar_gz_bytes(ctrl_entries)
    data_tar = _tar_gz_bytes([('./' + p.lstrip('/'), m, d) for p, m, d in data_entries])
    blob = b'!<arch>\n' + _ar_member('debian-binary', b'2.0\n') + _ar_member('control.tar.gz', ctrl_tar) + _ar_member('data.tar.gz', data_tar)
    path.write_bytes(blob)
    return blob


def _write_timing_dir(root: Path, runs: int = 2) -> tuple[dict, dict, dict]:
    matrix = 'rate,frames,taps,banks,blocks,over_budget\n' + ''.join(
        f'{r},{f},{t},{b},30000,0\n' for r in (44100, 48000) for f in (32, 64, 128)
        for t in (512, 8192) for b in (1, 2))
    steps, hashes, summaries = {}, {}, {}
    names = ['rt', 'rt_extended'] + [f'rt_extended_{i}' for i in range(2, runs + 1)] + ['host_rt']
    for name in names:
        steps[name] = steps[name + '_deadline'] = 'PASS'
        if name.startswith('rt_extended'):
            summaries[name.replace('rt_extended', 'extended_benchmark')] = dict(blocks=720000, over_budget=0)
        for suffix in (('.csv',) if name == 'host_rt' else ('.csv', '_events.csv')):
            p = root / (name + suffix)
            p.write_text(matrix)
            hashes[p.name] = package.digest(p.read_bytes())
    return steps, hashes, summaries


def _make_elf64(machine_code: int, text: bytes = b'\x90\x90\xc3\x00', *,
                debug_info: bytes | None = None, debuglink: bytes | None = None) -> bytes:
    """Build a valid minimal ELF64 with .text (SHF_ALLOC) and optional debug/debuglink sections."""
    sections = [('', 0, 0, b''), ('.text', 1, 0x6, text)]  # SHT_PROGBITS, SHF_ALLOC|SHF_EXECINSTR
    if debug_info is not None:
        sections.append(('.debug_info', 1, 0, debug_info))
    if debuglink is not None:
        sections.append(('.gnu_debuglink', 1, 0, debuglink))
    shstrtab = b'\x00'
    name_offs = []
    for name, _, _, _ in sections:
        if not name:
            name_offs.append(0)
        else:
            name_offs.append(len(shstrtab))
            shstrtab += name.encode('ascii') + b'\x00'
    shstr_name_off = len(shstrtab)
    shstrtab += b'.shstrtab\x00'
    sections.append(('.shstrtab', 3, 0, shstrtab))  # SHT_STRTAB
    name_offs.append(shstr_name_off)

    body = bytearray(64)
    sec_offsets = []
    for _, _, _, payload in sections:
        sec_offsets.append(len(body))
        body.extend(payload)
    shoff = len(body)
    for (name, stype, sflags, payload), noff, soff in zip(sections, name_offs, sec_offsets):
        body.extend(struct.pack('<IIQQQQIIQQ', noff, stype, sflags, 0, soff, len(payload), 0, 0, 1, 0))
    ehdr = struct.pack(
        '<16sHHIQQQIHHHHHH',
        b'\x7fELF\x02\x01\x01' + bytes(9),
        2,              # ET_EXEC
        machine_code,
        1,              # EV_CURRENT
        0, 0, shoff, 0,
        64, 0, 0, 64, len(sections), len(sections) - 1,
    )
    body[0:64] = ehdr
    return bytes(body)


def _build_synthetic_deb_release(files: dict, root: Path, arch: str, deb_version: str = '1.0.0-1',
                                 *, elf_override: tuple[str, bytes, int] | None = None,
                                 extra_lv2_file: tuple[str, int, bytes] | None = None,
                                 ttl_override: bytes | None = None,
                                 studio_conf_override: bytes | None = None,
                                 source_sha_override: str | None = None,
                                 strip_deb_elfs: bool = False,
                                 record_deb_binding: bool = False,
                                 bad_dep: str | None = None,
                                 pipedal_conffile_sudoers: bool = False) -> tuple[Path, Path]:
    machine = package.ARCH_TO_MACHINE[arch]
    elf_code = package.ELF_MACHINE[machine]
    unstripped_elf = _make_elf64(elf_code, b'\x90\x90\xc3\x00', debug_info=b'DWARF-TEST-PAYLOAD')
    packaged_elf = _make_elf64(elf_code, b'\x90\x90\xc3\x00', debuglink=b'resomatcha.debug\x00') if strip_deb_elfs else unstripped_elf

    qual_dir = root / 'qual'
    qual_dir.mkdir()
    steps, timing_hashes, summaries = _write_timing_dir(qual_dir, runs=2)
    for step in ('test_inventory', 'ctest', 'ctest_execution', 'lilv', 'metadata', 'bundle_metadata', 'worker_large'):
        steps[step] = 'PASS'
    art_hashes = {k: package.digest(unstripped_elf) for k in package.QUAL_REQUIRED_ARTIFACTS}
    art_hashes['ResoMatcha.lv2/manifest.ttl'] = package.digest(files['bundle/manifest.ttl'])
    art_hashes['ResoMatcha.lv2/plugin.ttl'] = package.digest(files['bundle/plugin.ttl'])
    alloc_hashes = {k: package.elf_alloc_digest(unstripped_elf) for k in package.QUAL_TO_DEB_ELF}
    report = dict(
        version=package.LABEL,
        extended_runs=2,
        automated_result='PASS',
        source_sha256=source_sha_override if source_sha_override is not None else package.source_digest(files),
        source_files=len(files),
        sdk_required_configuration=True,
        release_configuration=True,
        full_validation_configuration=True,
        machine=machine,
        steps=steps,
        timing_sha256=timing_hashes,
        sha256=art_hashes,
        elf_alloc_sha256=alloc_hashes,
        **summaries,
    )

    deb_dir = root / 'debs'
    deb_dir.mkdir()
    elf_for = lambda rel: (elf_override[1], elf_override[2]) if (elf_override and elf_override[0] == rel) else (packaged_elf, 0o755)
    lv2_files = [
        ('usr/lib/lv2/ResoMatcha.lv2/manifest.ttl', 0o644, ttl_override if ttl_override is not None else files['bundle/manifest.ttl']),
        ('usr/lib/lv2/ResoMatcha.lv2/plugin.ttl', 0o644, files['bundle/plugin.ttl']),
        ('usr/lib/lv2/ResoMatcha.lv2/resomatcha.so', 0o644, elf_for('usr/lib/lv2/ResoMatcha.lv2/resomatcha.so')[0]),
    ]
    if extra_lv2_file:
        lv2_files.append(extra_lv2_file)
    tools_files = []
    for rel in sorted(package.DEB_EXPECTED_FILES['resomatcha-tools']):
        if rel in package.DEB_ELF_EXECUTABLES:
            payload, mode = elf_for(rel)
            tools_files.append((rel, mode, payload))
        else:
            tools_files.append((rel, 0o644, b'# static completion\n'))
    studio_files = [
        ('usr/bin/resomatcha-studio', elf_for('usr/bin/resomatcha-studio')[1], elf_for('usr/bin/resomatcha-studio')[0]),
        ('usr/lib/systemd/system/resomatcha-studio.service', 0o644, files['debian/resomatcha-studio.service']),
        ('usr/lib/tmpfiles.d/resomatcha-studio.conf', 0o644, files['debian/resomatcha-studio.tmpfiles']),
        ('etc/resomatcha/studio.conf', 0o644, studio_conf_override if studio_conf_override is not None else files['deploy/studio.conf']),
    ]
    pipedal_files = [
        ('usr/libexec/resomatcha/resomatcha-audio-ctl', 0o755, files['tools/resomatcha-audio-ctl']),
        ('usr/lib/systemd/system/resomatcha-studio.service.d/10-pipedal.conf', 0o644, files['debian/resomatcha-pipedal.10-pipedal.conf']),
        ('usr/lib/tmpfiles.d/resomatcha-pipedal.conf', 0o644, files['debian/resomatcha-pipedal.tmpfiles']),
        ('usr/share/resomatcha/pipedal.sudoers', 0o644, files['debian/pipedal.sudoers']),
    ]
    pipedal_conffiles = None
    if pipedal_conffile_sudoers:
        pipedal_files.append(('etc/sudoers.d/resomatcha-studio', 0o440, files['debian/pipedal.sudoers']))
        pipedal_conffiles = '/etc/sudoers.d/resomatcha-studio\n'

    lv2_dep = bad_dep if bad_dep else 'libc6 (>= 2.38), libssl3t64'
    debs = [
        (f'resomatcha-lv2_{deb_version}_{arch}.deb',
         f'Package: resomatcha-lv2\nVersion: {deb_version}\nArchitecture: {arch}\nDepends: {lv2_dep}\n',
         lv2_files, None),
        (f'resomatcha-tools_{deb_version}_{arch}.deb',
         f'Package: resomatcha-tools\nVersion: {deb_version}\nArchitecture: {arch}\nDepends: libc6 (>= 2.38)\n',
         tools_files, None),
        (f'resomatcha-studio_{deb_version}_{arch}.deb',
         f'Package: resomatcha-studio\nVersion: {deb_version}\nArchitecture: {arch}\nDepends: adduser, resomatcha-tools (= {deb_version})\n',
         studio_files, '/etc/resomatcha/studio.conf\n'),
        (f'resomatcha-pipedal_{deb_version}_{arch}.deb',
         f'Package: resomatcha-pipedal\nVersion: {deb_version}\nArchitecture: {arch}\nDepends: alsa-utils, resomatcha-studio (= {deb_version}), sudo\n',
         pipedal_files, pipedal_conffiles),
    ]
    deb_blobs = {}
    for name, ctrl, entries, conf in debs:
        deb_blobs[name] = _make_deb(deb_dir / name, ctrl, entries, conf)

    if record_deb_binding:
        report['deb_sha256'] = {name: package.digest(blob) for name, blob in deb_blobs.items()}
        report['deb_elf_sha256'] = {
            deb_rel: package.digest(elf_for(deb_rel)[0]) for deb_rel in package.QUAL_TO_DEB_ELF.values()
        }
    report_path = qual_dir / 'report.json'
    report_path.write_text(json.dumps(report))

    stem = f'{package.STEM}-debian13-{arch}'
    inner_sums = ''.join(f'{package.digest(blob)}  {name}\n' for name, blob in deb_blobs.items()).encode('utf-8')
    tar_entries = [(f'{stem}/{name}', 0o644, blob) for name, blob in deb_blobs.items()]
    tar_entries.append((f'{stem}/SHA256SUMS', 0o644, inner_sums))
    tar_name = f'{stem}.tar.gz'
    tar_bytes = _tar_gz_bytes(tar_entries)
    (deb_dir / tar_name).write_bytes(tar_bytes)

    outer_sums = ''.join(f'{package.digest(blob)}  {name}\n' for name, blob in deb_blobs.items())
    outer_sums += f'{package.digest(tar_bytes)}  {tar_name}\n'
    (deb_dir / 'SHA256SUMS').write_text(outer_sums)
    return deb_dir, report_path


class Distribution(unittest.TestCase):
    def test_contamination(self):
        buf = io.BytesIO()
        with zipfile.ZipFile(buf, 'w') as nested:
            nested.writestr('x', 'sample')
        for name, data in [
            ('docs/private.bin', b'text'), ('tools/reference_' + 'oracle.py', b'pass'),
            ('examples/flat.gtprofile', b'changed'), ('tests/a.py', b'#' + buf.getvalue()),
            ('src/x.hpp', b'\x7fELF\0'), ('src/a.cpp', b'1.0\n' * 1000),
            ('README.md', b'x' * 200), ('docs/x.md', b'/Users/' + b'example/file'),
            ('tests/foo.py', b'-----BEGIN ' + b'PRIVATE KEY-----'),
        ]:
            with self.subTest(name=name), self.assertRaises(ValueError):
                package.check_source(name, data)

    def test_examples(self):
        for name, content in examples():
            self.assertEqual((package.ROOT / 'examples' / name).read_bytes(), content.encode('ascii'))

    def test_repeated_evidence(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            steps, hashes, summaries = _write_timing_dir(root, runs=3)
            report = dict(extended_runs=3, steps=steps, timing_sha256=hashes, **summaries)
            self.assertEqual(len(package.timing_files(report, root)), 9)
            for key in ('rt_extended_2', 'rt_extended_3_deadline'):
                steps[key] = 'FAIL'
                self.assertRaises(ValueError, package.timing_files, report, root)
                del steps[key]
                self.assertRaises(ValueError, package.timing_files, report, root)
                steps[key] = 'PASS'
            report['extended_runs'] = 2
            self.assertRaises(ValueError, package.timing_files, report, root)
            report['extended_runs'] = 3
            (root / 'rt_extended_2_events.csv').write_text('changed')
            self.assertRaises(ValueError, package.timing_files, report, root)
            (root / 'rt_extended_2_events.csv').unlink()
            self.assertRaises(ValueError, package.timing_files, report, root)

    def test_source_archive_clean_and_deterministic(self):
        files = package.source()
        self.assertFalse(any(n.endswith('profile_library.py') for n in files))
        self.assertFalse(any('resomatcha-setup' in n for n in files))
        self.assertRaises(ValueError, package.check_source, 'tests/profile_library.py', b'# retired')
        self.assertIn('go.mod', files)
        self.assertNotIn('studio/go.mod', files)
        self.assertIn('internal/input/input.go', files)
        self.assertIn('tests/interop/cli_test.go', files)
        self.assertIn('tests/integration/studio_api_test.go', files)
        z1 = package.archive_source(files)
        z2 = package.archive_source(files)
        self.assertEqual(z1, z2)
        with zipfile.ZipFile(io.BytesIO(z1)) as z:
            self.assertFalse(any(n.endswith('profile_library.py') for n in z.namelist()))
            self.assertNotIn('resomatcha/build/resomatcha-library', z.namelist())
            self.assertIn('resomatcha/tools/configure-debian-qual.sh', z.namelist())
            info = z.getinfo('resomatcha/tools/configure-debian-qual.sh')
            self.assertEqual((info.external_attr >> 16) & 0o777, 0o755)
        build_deb = files['tools/build-deb.sh'].decode('utf-8')
        self.assertNotIn('cp -a "$ROOT/debian"', build_deb)
        self.assertIn('--verify-deb-release "$STAGE"', build_deb)

    def test_deb_release_verification(self):
        files = package.source()
        for arch in ('amd64', 'arm64'):
            wrong_elf = _make_elf64(183 if arch == 'amd64' else 62, b'\x90\x90\xc3\x00')
            good_elf = _make_elf64(62 if arch == 'amd64' else 183, b'\x90\x90\xc3\x00')
            different_build_elf = _make_elf64(62 if arch == 'amd64' else 183, b'\x90\x90\xc3\xff')
            with self.subTest(arch=arch, case='valid'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(files, Path(tmp), arch)
                res = package.verify_deb_release(files, deb_dir, arch, report_path)
                self.assertEqual(res['arch'], arch)

            with self.subTest(arch=arch, case='valid_stripped_deb_elfs'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, strip_deb_elfs=True, record_deb_binding=True)
                res = package.verify_deb_release(files, deb_dir, arch, report_path)
                self.assertEqual(res['source_sha256'], package.source_digest(files))

            with self.subTest(arch=arch, case='mismatched_source_sha256'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, source_sha_override='0' * 64)
                self.assertRaisesRegex(ValueError, 'source_sha256', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='missing_source_sha256'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(files, Path(tmp), arch)
                rep = json.loads(report_path.read_text())
                del rep['source_sha256']
                report_path.write_text(json.dumps(rep))
                self.assertRaisesRegex(ValueError, 'source_sha256', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='mismatched_build_elf_rejected'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, elf_override=('usr/libexec/resomatcha/resomatcha-dsp', different_build_elf, 0o755))
                self.assertRaisesRegex(ValueError, 'does not match qualified', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='stale_studio_conf_rejected'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, studio_conf_override=b'# stale config\n')
                self.assertRaisesRegex(ValueError, 'stale or modified', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='tampered_deb_binding_rejected'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, strip_deb_elfs=True, record_deb_binding=True)
                rep = json.loads(report_path.read_text())
                rep['deb_sha256'][f'resomatcha-tools_1.0.0-1_{arch}.deb'] = 'f' * 64
                report_path.write_text(json.dumps(rep))
                self.assertRaisesRegex(ValueError, 'deb_sha256', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='wrong_elf_arch'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, elf_override=('usr/bin/resomatcha', wrong_elf, 0o755))
                self.assertRaisesRegex(ValueError, 'ELF', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='wrong_dsp_elf_arch'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, elf_override=('usr/libexec/resomatcha/resomatcha-dsp', wrong_elf, 0o755))
                self.assertRaisesRegex(ValueError, 'ELF', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='not_executable'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, elf_override=('usr/bin/resomatcha', good_elf, 0o644))
                self.assertRaisesRegex(ValueError, 'executable', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='file_overlap'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, extra_lv2_file=('usr/bin/resomatcha', 0o755, good_elf))
                self.assertRaisesRegex(ValueError, 'overlap', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='source_only_helper_in_deb_rejected'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, extra_lv2_file=('usr/bin/studio-service.sh', 0o755, b'#!/bin/bash\n'))
                self.assertRaisesRegex(ValueError, 'source-only deploy helper', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='retired_cli_rejected'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, extra_lv2_file=('usr/bin/resomatcha-ir', 0o755, good_elf))
                self.assertRaisesRegex(ValueError, 'retired', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='forbidden_shell_dep'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, bad_dep='libc6, zsh')
                self.assertRaisesRegex(ValueError, 'forbidden', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='stale_ttl'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, ttl_override=b'# stale manifest\n')
                self.assertRaisesRegex(ValueError, 'stale', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='forbidden_python_dep'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, bad_dep='libc6, python3')
                self.assertRaisesRegex(ValueError, 'forbidden', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='unqualified_tarball_rejected'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(files, Path(tmp), arch)
                (deb_dir / f'{package.STEM}-debian13-{arch}-unqualified.tar.gz').write_bytes(b'x')
                self.assertRaisesRegex(ValueError, 'unqualified', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='tampered_timing_csv'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(files, Path(tmp), arch)
                (report_path.parent / 'rt_extended_2.csv').write_text('tampered')
                self.assertRaisesRegex(ValueError, 'timing', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='sudoers_conffile_rejected'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(
                    files, Path(tmp), arch, pipedal_conffile_sudoers=True)
                self.assertRaisesRegex(ValueError, 'conffile', package.verify_deb_release, files, deb_dir, arch, report_path)

            with self.subTest(arch=arch, case='failed_report'), tempfile.TemporaryDirectory() as tmp:
                deb_dir, report_path = _build_synthetic_deb_release(files, Path(tmp), arch)
                rep = json.loads(report_path.read_text())
                rep['automated_result'] = 'FAIL'
                report_path.write_text(json.dumps(rep))
                self.assertRaises(ValueError, package.verify_deb_release, files, deb_dir, arch, report_path)

    def test_debian_config_parser_parity_and_edge_cases(self):
        """All 7 Debian maintainer scripts and deploy/studio-service.sh share deploy/lib/studio-conf.sh."""
        import re
        import subprocess

        canonical_path = package.ROOT / 'deploy' / 'lib' / 'studio-conf.sh'
        ref_text = canonical_path.read_text(encoding='utf-8')
        self.assertIn('parse_studio_conf_var() {', ref_text)
        self.assertIn('resolve_studio_state_file() {', ref_text)
        ref = ref_text

        scripts = [
            'debian/resomatcha-studio.preinst',
            'debian/resomatcha-studio.prerm',
            'debian/resomatcha-tools.preinst',
            'debian/resomatcha-tools.prerm',
            'debian/resomatcha-pipedal.preinst',
            'debian/resomatcha-pipedal.prerm',
            'debian/resomatcha-pipedal.postinst',
        ]
        for rel in scripts:
            text = (package.ROOT / rel).read_text(encoding='utf-8')
            self.assertIn('\n#RESOMATCHA_STUDIO_CONF_PARSER#\n', text, f'shared parser marker missing in {rel}')
            self.assertNotIn('parse_studio_conf_var()', text, f'inline duplicate parser still present in {rel}')
            self.assertNotIn('get_state_file()', text, f'duplicate get_state_file() still present in {rel}')
            if not rel.endswith('.postinst'):
                self.assertIn('resolve_studio_state_file', text, f'missing shared resolve_studio_state_file call in {rel}')
        rules_text = (package.ROOT / 'debian' / 'rules').read_text(encoding='utf-8')
        self.assertIn('override_dh_installdeb:', rules_text)
        self.assertIn('#RESOMATCHA_STUDIO_CONF_PARSER#', rules_text)
        self.assertIn('deploy/lib/studio-conf.sh', rules_text)
        common_text = (package.ROOT / 'deploy' / 'lib' / 'common.sh').read_text(encoding='utf-8')
        self.assertIn('studio-conf.sh', common_text)

        # Execute the exact extracted POSIX sh function against synthetic studio.conf inputs.
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            conf = root / 'studio.conf'
            fn_src = ref.replace('conf="/etc/resomatcha/studio.conf"', f'conf="{conf}"')

            def run_parse(key: str) -> subprocess.CompletedProcess:
                harness = f'set -e\n{fn_src}\nparse_studio_conf_var "test-pkg" "{key}"\n'
                return subprocess.run(['/bin/sh', '-c', harness], capture_output=True, text=True)

            # 1. Missing config -> empty output, exit 0
            r = run_parse('RESOMATCHA_STATE_FILE')
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(r.stdout, '')

            # 2. Shipped deploy/studio.conf parses cleanly
            conf.write_bytes((package.ROOT / 'deploy' / 'studio.conf').read_bytes())
            r = run_parse('RESOMATCHA_STATE_FILE')
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(r.stdout.strip(), '/var/lib/resomatcha-studio/paused.json')
            r2 = run_parse('RESOMATCHA_LIBRARY_DIR')
            self.assertEqual(r2.returncode, 0, r2.stderr)
            self.assertEqual(r2.stdout, '')

            # 3. Whitespace, # and ; comments, single/double quotes, escapes, duplicates (last wins),
            #    empty clearing, missing trailing newline, and non-execution of shell metacharacters.
            pwn = root / 'pwned'
            conf.write_text(
                '  # hash comment\n'
                '  ; semicolon comment\n'
                '  RESOMATCHA_STATE_FILE =/wrong\n'.replace(' =', '=')  # valid indented key
                + f'RESOMATCHA_STATE_FILE="$(touch {pwn})"\n'
                + 'RESOMATCHA_LIBRARY_DIR=/first\n'
                + '  RESOMATCHA_LIBRARY_DIR="/var/lib/my \\"studio\\"/profiles"  \n'
                + "RESOMATCHA_EMPTY='/tmp/set'\n"
                + 'RESOMATCHA_EMPTY=""\n'
                + "  RESOMATCHA_NO_NL='/var/lib/no newline/paused.json'",  # no trailing newline
                encoding='utf-8',
            )
            r = run_parse('RESOMATCHA_STATE_FILE')
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(r.stdout.rstrip('\n'), f'$(touch {pwn})')
            self.assertFalse(pwn.exists(), 'config value was executed as shell code!')

            r = run_parse('RESOMATCHA_LIBRARY_DIR')
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(r.stdout.rstrip('\n'), '/var/lib/my "studio"/profiles')

            r = run_parse('RESOMATCHA_EMPTY')
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(r.stdout.strip(), '')

            r = run_parse('RESOMATCHA_NO_NL')
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(r.stdout.rstrip('\n'), '/var/lib/no newline/paused.json')

            # 3b. Unrelated malformed lines do not break parsing (matching systemd EnvironmentFile)
            conf.write_text(
                'RESOMATCHA_ALSA_DEVICE=$(touch ' + str(pwn) + ')\n'
                'MALFORMED LINE WITHOUT EQUALS\n'
                '  RESOMATCHA_STATE_FILE="/var/lib/resomatcha-studio/paused.json"\n',
                encoding='utf-8',
            )
            r = run_parse('RESOMATCHA_STATE_FILE')
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(r.stdout.strip(), '/var/lib/resomatcha-studio/paused.json')
            self.assertFalse(pwn.exists(), 'unrelated value was executed as shell code!')

            # 4. Reject malformed / ambiguous inputs targeting the queried key
            for bad_name, content in [
                ('unclosed_double', 'RESOMATCHA_STATE_FILE="/tmp/paused.json\n'),
                ('unclosed_single', "RESOMATCHA_STATE_FILE='/tmp/paused.json\n"),
                ('trailing_after_quote', 'RESOMATCHA_STATE_FILE="/tmp/a" extra\n'),
                ('line_continuation', 'RESOMATCHA_STATE_FILE=/tmp/a\\\n/b\n'),
                ('prev_line_continuation', 'OTHER=foo\\\nRESOMATCHA_STATE_FILE=/tmp/a\n'),
                ('space_before_eq', 'RESOMATCHA_STATE_FILE = /tmp/a\n'),
                ('ambiguous_unquoted_quote', 'RESOMATCHA_STATE_FILE=/tmp/"a"\n'),
                ('missing_equals', 'RESOMATCHA_STATE_FILE\n'),
                ('error_after_valid_match', 'RESOMATCHA_STATE_FILE=/tmp/ok\nRESOMATCHA_STATE_FILE="/unclosed\n'),
            ]:
                with self.subTest(bad=bad_name):
                    conf.write_text(content, encoding='utf-8')
                    r = run_parse('RESOMATCHA_STATE_FILE')
                    self.assertNotEqual(r.returncode, 0, f'{bad_name} should fail')
                    self.assertEqual(r.stdout, '', f'{bad_name} leaked stdout on failure')

            # 5. Reject symlink, non-regular, and unreadable config, and ensure nested $(get_state_file) propagates errors.
            real = root / 'real.conf'
            real.write_text('RESOMATCHA_STATE_FILE=/tmp/a\n', encoding='utf-8')
            conf.unlink()
            conf.symlink_to(real)
            r = run_parse('RESOMATCHA_STATE_FILE')
            self.assertNotEqual(r.returncode, 0, 'symlink config should fail')
            conf.unlink()
            if os.geteuid() != 0:
                conf.write_text('RESOMATCHA_STATE_FILE=/tmp/a\n', encoding='utf-8')
                conf.chmod(0o000)
                try:
                    r = run_parse('RESOMATCHA_STATE_FILE')
                    self.assertNotEqual(r.returncode, 0, 'unreadable config should fail')
                finally:
                    conf.chmod(0o600)
                    conf.unlink()
            conf.write_text('RESOMATCHA_STATE_FILE="/unclosed\n', encoding='utf-8')
            nested_harness = (
                f'set -e\n{fn_src}\n'
                'sf=$(resolve_studio_state_file "test-pkg") || exit 42\n'
                'printf "LEAKED:%s\\n" "$sf"\n'
            )
            for shell_bin in ('/bin/sh', 'bash'):
                r = subprocess.run([shell_bin, '-c', nested_harness], capture_output=True, text=True)
                self.assertEqual(r.returncode, 42, f'{shell_bin} failed to propagate parse error: rc={r.returncode} out={r.stdout!r} err={r.stderr!r}')
                self.assertNotIn('LEAKED:', r.stdout)

            # 6. Shared resolve_studio_state_file() parity across /bin/sh and bash from a different CWD:
            #    default, absolute, relative, nested relative, spaces, unset/empty, and invalid values.
            def run_resolve(shell_bin: str, conf_path: Path, cwd: Path) -> subprocess.CompletedProcess:
                src_mod = ref.replace('conf="/etc/resomatcha/studio.conf"', f'conf="{conf_path}"')
                harness = f'set -e\n{src_mod}\nresolve_studio_state_file "test-pkg"\n'
                return subprocess.run([shell_bin, '-c', harness], cwd=str(cwd), capture_output=True, text=True)

            other_cwd = root / 'other_cwd'
            other_cwd.mkdir()
            valid_cases = [
                ('unset', 'RESOMATCHA_STUDIO_PORT=8085\n', '/var/lib/resomatcha-studio/paused.json'),
                ('abs', 'RESOMATCHA_STATE_FILE=/var/lib/custom/paused.json\n', '/var/lib/custom/paused.json'),
                ('rel_simple', 'RESOMATCHA_STATE_FILE=paused.json\n', '/var/lib/resomatcha-studio/paused.json'),
                ('rel_dot_slash', 'RESOMATCHA_STATE_FILE=./paused.json\n', '/var/lib/resomatcha-studio/./paused.json'),
                ('rel_nested', 'RESOMATCHA_STATE_FILE=state/sub/paused.json\n', '/var/lib/resomatcha-studio/state/sub/paused.json'),
                ('rel_spaces', 'RESOMATCHA_STATE_FILE="my state/paused file.json"\n', '/var/lib/resomatcha-studio/my state/paused file.json'),
                ('abs_spaces', 'RESOMATCHA_STATE_FILE="/var/lib/my state/paused.json"\n', '/var/lib/my state/paused.json'),
            ]
            for name, content, want in valid_cases:
                conf.write_text(content, encoding='utf-8')
                for sh in ('/bin/sh', 'bash'):
                    r = run_resolve(sh, conf, other_cwd)
                    self.assertEqual(r.returncode, 0, f'{sh}/{name} failed: {r.stderr}')
                    self.assertEqual(r.stdout.rstrip('\n'), want, f'{sh}/{name}')

            for bad_name, content in [
                ('empty_quoted', 'RESOMATCHA_STATE_FILE=""\n'),
                ('empty_single', "RESOMATCHA_STATE_FILE=''\n"),
                ('empty_unquoted', 'RESOMATCHA_STATE_FILE=\n'),
                ('ws_only_double', 'RESOMATCHA_STATE_FILE="   "\n'),
                ('ws_only_single', "RESOMATCHA_STATE_FILE=' \t '\n"),
                ('leading_space', 'RESOMATCHA_STATE_FILE=" /var/lib/paused.json"\n'),
                ('trailing_space', 'RESOMATCHA_STATE_FILE="/var/lib/paused.json "\n'),
                ('both_spaces', 'RESOMATCHA_STATE_FILE=" /var/lib/paused.json "\n'),
                ('leading_tab', 'RESOMATCHA_STATE_FILE="\t/var/lib/paused.json"\n'),
                ('rel_dotdot_mid', 'RESOMATCHA_STATE_FILE=state/../paused.json\n'),
                ('abs_dotdot_mid', 'RESOMATCHA_STATE_FILE=/var/lib/resomatcha-studio/../paused.json\n'),
                ('rel_dotdot_prefix', 'RESOMATCHA_STATE_FILE=../paused.json\n'),
                ('dir_trailing_slash', 'RESOMATCHA_STATE_FILE=/var/lib/resomatcha-studio/\n'),
                ('rel_dot', 'RESOMATCHA_STATE_FILE=.\n'),
                ('rel_dotdot', 'RESOMATCHA_STATE_FILE=..\n'),
                ('trailing_dot', 'RESOMATCHA_STATE_FILE=/var/lib/resomatcha-studio/.\n'),
            ]:
                conf.write_text(content, encoding='utf-8')
                for sh in ('/bin/sh', 'bash'):
                    r = run_resolve(sh, conf, other_cwd)
                    self.assertNotEqual(r.returncode, 0, f'{sh}/{bad_name} should fail')
                    self.assertEqual(r.stdout, '', f'{sh}/{bad_name} leaked stdout')

            # 7. Parent config directory type validation: missing dir OK; regular file, symlink,
            #    FIFO, and inaccessible dir MUST fail (never treated as missing studio.conf).
            missing_dir_conf = root / 'absent_dir' / 'studio.conf'
            for sh in ('/bin/sh', 'bash'):
                r = run_resolve(sh, missing_dir_conf, other_cwd)
                self.assertEqual(r.returncode, 0, f'{sh}/absent_dir failed: {r.stderr}')
                self.assertEqual(r.stdout.rstrip('\n'), '/var/lib/resomatcha-studio/paused.json')

            file_as_dir = root / 'file_as_dir'
            file_as_dir.write_text('not a dir\n', encoding='utf-8')
            for sh in ('/bin/sh', 'bash'):
                r = run_resolve(sh, file_as_dir / 'studio.conf', other_cwd)
                self.assertNotEqual(r.returncode, 0, f'{sh}/file_as_dir should fail')
                self.assertEqual(r.stdout, '')

            symlink_dir = root / 'symlink_dir'
            real_dir = root / 'real_dir'
            real_dir.mkdir()
            symlink_dir.symlink_to(real_dir)
            for sh in ('/bin/sh', 'bash'):
                r = run_resolve(sh, symlink_dir / 'studio.conf', other_cwd)
                self.assertNotEqual(r.returncode, 0, f'{sh}/symlink_dir should fail')

            fifo_dir = root / 'fifo_as_dir'
            os.mkfifo(fifo_dir)
            for sh in ('/bin/sh', 'bash'):
                r = run_resolve(sh, fifo_dir / 'studio.conf', other_cwd)
                self.assertNotEqual(r.returncode, 0, f'{sh}/fifo_as_dir should fail')

            if os.geteuid() != 0:
                locked_dir = root / 'locked_dir'
                locked_dir.mkdir()
                (locked_dir / 'studio.conf').write_text('RESOMATCHA_STATE_FILE=/tmp/x\n', encoding='utf-8')
                locked_dir.chmod(0o000)
                try:
                    for sh in ('/bin/sh', 'bash'):
                        r = run_resolve(sh, locked_dir / 'studio.conf', other_cwd)
                        self.assertNotEqual(r.returncode, 0, f'{sh}/locked_dir should fail')
                finally:
                    locked_dir.chmod(0o700)


if __name__ == '__main__':
    unittest.main()
