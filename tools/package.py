#!/usr/bin/env python3
"""Build a clean source ZIP and verify formal Debian release packages against qualification evidence."""
import argparse
import csv
import hashlib
import io
import json
from pathlib import Path
import re
import struct
import subprocess
import tarfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
LABEL = re.search(r'set\(RESOMATCHA_RELEASE_LABEL "([^"]+)"', (ROOT / 'CMakeLists.txt').read_text())[1]
STEM = 'resomatcha-v' + LABEL
ARCH_TO_MACHINE = {'amd64': 'x86_64', 'arm64': 'aarch64'}
ELF_MACHINE = {'x86_64': 62, 'aarch64': 183}

DEB_EXPECTED_FILES = {
    'resomatcha-lv2': {
        'usr/lib/lv2/ResoMatcha.lv2/manifest.ttl',
        'usr/lib/lv2/ResoMatcha.lv2/plugin.ttl',
        'usr/lib/lv2/ResoMatcha.lv2/resomatcha.so',
    },
    'resomatcha-tools': {
        'usr/bin/resomatcha',
        'usr/libexec/resomatcha/resomatcha-dsp',
        'usr/share/bash-completion/completions/resomatcha',
        'usr/share/zsh/vendor-completions/_resomatcha',
        'usr/share/fish/vendor_completions.d/resomatcha.fish',
    },
    'resomatcha-studio': {
        'usr/bin/resomatcha-studio',
        'usr/lib/systemd/system/resomatcha-studio.service',
        'usr/lib/tmpfiles.d/resomatcha-studio.conf',
        'etc/resomatcha/studio.conf',
    },
    'resomatcha-pipedal': {
        'usr/libexec/resomatcha/resomatcha-audio-ctl',
        'usr/lib/systemd/system/resomatcha-studio.service.d/10-pipedal.conf',
        'usr/lib/tmpfiles.d/resomatcha-pipedal.conf',
        'usr/share/resomatcha/pipedal.sudoers',
    },
}
DEB_ELF_EXECUTABLES = {
    'usr/bin/resomatcha',
    'usr/libexec/resomatcha/resomatcha-dsp',
    'usr/bin/resomatcha-studio',
}
DEB_ELF_MODULES = {'usr/lib/lv2/ResoMatcha.lv2/resomatcha.so'}
QUAL_TO_DEB_ELF = {
    'ResoMatcha.lv2/resomatcha.so': 'usr/lib/lv2/ResoMatcha.lv2/resomatcha.so',
    'resomatcha': 'usr/bin/resomatcha',
    'resomatcha-dsp': 'usr/libexec/resomatcha/resomatcha-dsp',
    'resomatcha-studio': 'usr/bin/resomatcha-studio',
}
DEB_STATIC_SOURCE_MAP = {
    'usr/lib/lv2/ResoMatcha.lv2/manifest.ttl': 'bundle/manifest.ttl',
    'usr/lib/lv2/ResoMatcha.lv2/plugin.ttl': 'bundle/plugin.ttl',
    'usr/lib/systemd/system/resomatcha-studio.service': 'debian/resomatcha-studio.service',
    'usr/lib/tmpfiles.d/resomatcha-studio.conf': 'debian/resomatcha-studio.tmpfiles',
    'etc/resomatcha/studio.conf': 'deploy/studio.conf',
    'usr/lib/systemd/system/resomatcha-studio.service.d/10-pipedal.conf': 'debian/resomatcha-pipedal.10-pipedal.conf',
    'usr/lib/tmpfiles.d/resomatcha-pipedal.conf': 'debian/resomatcha-pipedal.tmpfiles',
    'usr/share/resomatcha/pipedal.sudoers': 'debian/pipedal.sudoers',
}
QUAL_REQUIRED_ARTIFACTS = {
    'ResoMatcha.lv2/resomatcha.so',
    'ResoMatcha.lv2/manifest.ttl',
    'ResoMatcha.lv2/plugin.ttl',
    'resomatcha',
    'resomatcha-dsp',
    'resomatcha-studio',
    'resomatcha-qualification-rt',
    'resomatcha-qualification-host',
}
RETIRED_DEB_FILES = {
    'usr/bin/resomatcha-ir',
    'usr/bin/resomatcha-capture',
    'usr/bin/resomatcha-quality',
    'usr/bin/resomatcha-library',
}
FORBIDDEN_DEB_DEPENDS = re.compile(
    r'(?:^|,\s*)(?:python|golang|cmake|g\+\+|gcc(?:[^a-z0-9-]|-[0-9]| |$)|nodejs|pipedal|lv2-dev|libssl-dev|bash-completion|zsh|fish)',
    re.I,
)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def source_digest(files):
    """Canonical SHA-256 identity digest over all tracked source files."""
    manifest = ''.join(f'{digest(data)}  {name}\n' for name, data in sorted(files.items()))
    return digest(manifest.encode('utf-8'))


def elf_alloc_digest(data):
    """Hash allocated (SHF_ALLOC, non-NOBITS) ELF64 sections excluding build-id notes.

    Invariant to dh_strip / strip / dh_dwz / .gnu_debuglink / .debug_* / .symtab / .comment
    while detecting any change in compiled machine code, rodata, data, or dynamic symbols.
    """
    if len(data) < 64 or data[:4] != b'\x7fELF' or data[4] != 2 or data[5] != 1:
        raise ValueError('expected 64-bit little-endian ELF')
    e_shoff = struct.unpack_from('<Q', data, 40)[0]
    e_shentsize, e_shnum, e_shstrndx = struct.unpack_from('<HHH', data, 58)
    if (e_shoff == 0 or e_shnum == 0 or e_shentsize < 64 or e_shstrndx >= e_shnum
            or e_shoff + e_shnum * e_shentsize > len(data)):
        raise ValueError('ELF missing valid section header table')

    def read_sh(idx):
        return struct.unpack_from('<IIQQQQIIQQ', data, e_shoff + idx * e_shentsize)

    str_sh = read_sh(e_shstrndx)
    str_off, str_size = str_sh[4], str_sh[5]
    if str_off + str_size > len(data):
        raise ValueError('ELF section string table out of bounds')
    strtab = data[str_off:str_off + str_size]

    def sec_name(name_off):
        if name_off >= len(strtab):
            return ''
        end = strtab.find(b'\x00', name_off)
        return strtab[name_off:end].decode('ascii', errors='replace') if end != -1 else ''

    h = hashlib.sha256()
    count = 0
    shf_alloc = 0x2
    sht_nobits = 8
    sht_note = 7
    for idx in range(e_shnum):
        sh_name, sh_type, sh_flags, _, sh_offset, sh_size, _, _, _, _ = read_sh(idx)
        if not (sh_flags & shf_alloc) or sh_type == sht_nobits:
            continue
        name = sec_name(sh_name)
        if sh_type == sht_note and name in ('.note.gnu.build-id', '.note.go.buildid'):
            continue
        if sh_offset + sh_size > len(data):
            raise ValueError(f'ELF section {name} out of bounds')
        h.update(f'{name}:{sh_type}:{sh_flags}:{sh_size}\n'.encode('ascii'))
        h.update(data[sh_offset:sh_offset + sh_size])
        count += 1
    if count == 0:
        raise ValueError('ELF has no allocated code/data sections')
    return h.hexdigest()


# Only reviewed synthetic examples may contain profile data.
EXAMPLES = {
    'examples/flat.gtprofile': 'efa686c5439600db26a2660221441b4fe88459e4e4487df60b52029b881cd8da',
    'examples/synthetic-resonance.gtprofile': 'ed57dce10a13d8a5e46ac55d2c34c75fc606173ae9d14c5ab7825f570ca0c426',
}
TEXT_TYPES = {'.md', '.py', '.sh', '.cpp', '.hpp', '.ttl', '.go', '.mod', '.js', '.cjs',
              '.html', '.css', '.yml', '.service', '.conf', '.sudoers', '.tmpfiles',
              '.install', '.docs', '.preinst', '.prerm', '.postinst', '.postrm', '.Debian',
              '.lintian-overrides', '.manpages', '.1'}
SPECIAL = {'LICENSE', 'THIRD_PARTY_NOTICES', '.gitignore', 'CMakeLists.txt',
           'tools/resomatcha-audio-ctl', 'tools/source-files.txt',
           'debian/changelog', 'debian/control', 'debian/copyright',
           'debian/rules', 'debian/source/format', 'debian/watch'}
PRIVATE = re.compile(r'oracle|ip-review|patent-|code-provenance|distribution-audit|'
                     r'validation-results|release-decision|firmware|disassembly|decompil', re.I)
SENSITIVE = re.compile(r'-----BEGIN [A-Z ]*PRIVATE KEY-----|(?:gh[pousr]_|github_pat_)\w{30,}|'
                       r'AKIA[A-Z0-9]{16}|/(?:Users|home)/[\w.-]+/|[A-Za-z0-9+/]{128,}|'
                       r'(?:0x[0-9a-fA-F]{2},\s*){32,}|reference[_]oracle|XT-App v\d')


def check_text(name, data):
    # Nested archives and executable payloads are never source files.
    if (any(c < 32 and c not in (9, 10, 13) for c in data)
            or SENSITIVE.search(data.decode('utf-8'))):
        raise ValueError(f'unexpected binary, embedded data or private material: {name}')


def check_source(name, data):
    if name in EXAMPLES:
        if digest(data) != EXAMPLES[name]:
            raise ValueError(f'unreviewed example: {name}')
        return
    if (Path(name).name == 'profile_library.py' or PRIVATE.search(name)
            or (name not in SPECIAL and Path(name).suffix not in TEXT_TYPES)
            or data.startswith((b'GTP1 ', b'GTP2 ', b'GTP3 ', b'GTP4 ', b'MZ'))
            or re.search(rb'(?m)^(?:[0-9.eE+-]+[ \t]*\r?\n){100,}', data)):
        raise ValueError(f'unexpected source: {name}')
    check_text(name, data)


def source():
    files = {}
    for name in (ROOT / 'tools/source-files.txt').read_text().splitlines():
        path = ROOT / name
        if (not name or name in files or path.relative_to(ROOT).as_posix() != name
                or '..' in path.parts or '\\' in name):
            raise ValueError(f'invalid or duplicate entry {name}')
        if not path.is_file() or path.resolve() != path or not path.is_relative_to(ROOT):
            raise ValueError(f'invalid source entry {name}')
        files[name] = path.read_bytes()
        check_source(name, files[name])
    if not (SPECIAL | EXAMPLES.keys()) <= files.keys():
        raise ValueError('missing required source or license')
    project = re.search(r'project\(ResoMatcha VERSION ([0-9.]+) ', files['CMakeLists.txt'].decode())
    if not project or project[1] != LABEL.partition('-')[0]:
        raise ValueError('CMake version mismatch')
    version = LABEL.partition('-')[0]
    for name in ('CHANGELOG.md', 'CHANGELOG.ja.md'):
        headings = re.findall(r'^## (.+)$', files[name].decode(), re.MULTILINE)
        if not headings or headings[0] != version or any('-rc' in h for h in headings):
            raise ValueError(f'expected public release notes for {version} in {name}')
    for name in ('README.md', 'README.ja.md', 'docs/INSTALL.md', 'docs/INSTALL.ja.md',
                 'internal/library/service.go', 'studio/static/index.html',
                 'tools/qualify.py', 'tools/check-live.py'):
        if not re.search(rb'(?<![0-9.])' + re.escape(LABEL.encode()) + rb'(?![0-9.]|-rc)', files[name]):
            raise ValueError(f'version mismatch in {name}')
    for name, data in files.items():
        if not name.endswith('.md'):
            continue
        if not name.endswith('.ja.md') and name[:-3] + '.ja.md' not in files:
            raise ValueError(f'missing Japanese translation for {name}')
        for target in re.findall(r'\]\(([^)]+)\)', data.decode()):
            if target.startswith(('#', 'http:', 'https:')):
                continue
            rel = (ROOT / name).parent / target.split('#')[0]
            if rel.resolve().relative_to(ROOT).as_posix() not in files:
                raise ValueError(f'broken link in {name}: {target}')
    return files


def timing_files(evidence, directory):
    runs = evidence.get('extended_runs')
    if type(runs) is not int or not 1 <= runs <= 20:
        raise ValueError('invalid extended run count')
    names = ['rt', 'rt_extended'] + [f'rt_extended_{i}' for i in range(2, runs + 1)]
    expected = {name + suffix for name in names for suffix in ('.csv', '_events.csv')}
    expected.add('host_rt.csv')
    hashes = evidence['timing_sha256']
    steps = evidence['steps']
    expected_steps = {name + suffix for name in names for suffix in ('', '_deadline')}
    if (set(hashes) != expected or {k for k in steps if k.startswith('rt')} != expected_steps
            or {p.name for p in directory.glob('rt*.csv')} != expected - {'host_rt.csv'}):
        raise ValueError('inconsistent timing inventory')
    for name in names + ['host_rt']:
        if steps.get(name) != 'PASS' or steps.get(name + '_deadline') != 'PASS':
            raise ValueError(f'failed timing run: {name}')
    files = {}
    for filename in sorted(expected):
        path = directory / filename
        if path.is_symlink() or not path.is_file():
            raise ValueError(f'missing timing data: {filename}')
        data = path.read_bytes()
        if digest(data) != hashes[filename]:
            raise ValueError(f'timing data changed after testing: {filename}')
        files['validation/' + filename] = data
    for name in names[1:]:
        summary = evidence[name.replace('rt_extended', 'extended_benchmark')]
        rows = list(csv.DictReader(io.StringIO(files['validation/' + name + '.csv'].decode())))
        matrix = {(r, f, t, b) for r in (44100, 48000) for f in (32, 64, 128)
                  for t in (512, 8192) for b in (1, 2)}
        actual = {tuple(int(row[k]) for k in ('rate', 'frames', 'taps', 'banks')) for row in rows}
        if (actual != matrix or len(rows) != len(matrix) or summary['over_budget'] != 0
                or any(int(row['over_budget']) != 0 or int(row['blocks']) <= 0 for row in rows)
                or sum(int(row['blocks']) for row in rows) != summary['blocks']):
            raise ValueError(f'inconsistent extended run: {name}')
    return files


def check_elf(name, data, mode, machine, require_exec=True):
    arch = ELF_MACHINE.get(machine)
    if (len(data) < 64 or not data.startswith(b'\x7fELF\x02\x01\x01')
            or int.from_bytes(data[18:20], 'little') != arch):
        raise ValueError(f'expected {machine} ELF: {name}')
    if require_exec and not mode & 0o111:
        raise ValueError(f'not executable: {name}')


def _open_deb_tar(deb_path, member_name, payload):
    if member_name.endswith('.zst'):
        flag = '--ctrl-tarfile' if member_name.startswith('control.tar') else '--fsys-tarfile'
        raw = subprocess.check_output(['dpkg-deb', flag, str(deb_path)])
        return tarfile.open(fileobj=io.BytesIO(raw), mode='r:')
    return tarfile.open(fileobj=io.BytesIO(payload), mode='r:*')


def parse_deb(deb_path):
    """Parse a .deb ar archive into (control_fields, conffiles, regular_files)."""
    raw = Path(deb_path).read_bytes()
    if not raw.startswith(b'!<arch>\n'):
        raise ValueError(f'not a valid Debian ar archive: {deb_path}')
    pos = 8
    members = {}
    while pos < len(raw):
        if pos + 60 > len(raw):
            raise ValueError(f'truncated ar header in {deb_path}')
        hdr = raw[pos:pos + 60]
        if hdr[58:60] != b'`\n':
            raise ValueError(f'malformed ar entry magic in {deb_path}')
        name = hdr[0:16].decode('ascii').rstrip(' /')
        size = int(hdr[48:58].decode('ascii').strip())
        pos += 60
        if pos + size > len(raw):
            raise ValueError(f'truncated ar payload {name} in {deb_path}')
        members[name] = raw[pos:pos + size]
        pos += size + (size % 2)
    if members.get('debian-binary') != b'2.0\n':
        raise ValueError(f'unsupported debian-binary version in {deb_path}')

    ctrl_name = next((n for n in members if n.startswith('control.tar')), None)
    data_name = next((n for n in members if n.startswith('data.tar')), None)
    if not ctrl_name or not data_name:
        raise ValueError(f'missing control.tar or data.tar in {deb_path}')

    control_fields = {}
    conffiles = set()
    with _open_deb_tar(deb_path, ctrl_name, members[ctrl_name]) as ctar:
        for m in ctar.getmembers():
            rel = m.name.lstrip('./')
            if rel == 'control' and m.isfile():
                text = ctar.extractfile(m).read().decode('utf-8')
                last_key = None
                for line in text.splitlines():
                    if not line:
                        continue
                    if line[0] in (' ', '\t') and last_key:
                        control_fields[last_key] += '\n' + line.strip()
                    elif ':' in line:
                        k, v = line.split(':', 1)
                        last_key = k.strip()
                        control_fields[last_key] = v.strip()
            elif rel == 'conffiles' and m.isfile():
                for line in ctar.extractfile(m).read().decode('utf-8').splitlines():
                    if line.strip():
                        conffiles.add(line.strip())

    reg_files = {}
    with _open_deb_tar(deb_path, data_name, members[data_name]) as dtar:
        for m in dtar.getmembers():
            if not m.isfile():
                continue
            rel = m.name.lstrip('./')
            if rel in reg_files:
                raise ValueError(f'duplicate member in {deb_path}: {rel}')
            reg_files[rel] = (m.mode, dtar.extractfile(m).read())
    return control_fields, conffiles, reg_files


def verify_qualification_report(files, arch, report_path):
    """Validate a qualification report's architecture, source identity, timing evidence, and hashes."""
    if arch not in ARCH_TO_MACHINE:
        raise ValueError(f'unsupported architecture: {arch}')
    machine = ARCH_TO_MACHINE[arch]
    report_path = Path(report_path)
    evidence = json.loads(report_path.read_text())
    if (evidence.get('version') != LABEL
            or evidence.get('automated_result') != 'PASS'
            or evidence.get('sdk_required_configuration') is not True
            or evidence.get('release_configuration') is not True
            or evidence.get('full_validation_configuration') is not True
            or evidence.get('machine') != machine):
        raise ValueError(f'expected PASS SDK Release full-validation evidence for {LABEL} ({machine})')

    expected_src = source_digest(files)
    if evidence.get('source_sha256') != expected_src:
        raise ValueError(
            f"qualification source_sha256 mismatch: report has {evidence.get('source_sha256')!r}, "
            f'current source tree is {expected_src}'
        )

    required_steps = {
        'test_inventory', 'ctest', 'ctest_execution', 'lilv', 'metadata', 'bundle_metadata',
        'rt', 'rt_deadline', 'rt_extended', 'rt_extended_deadline',
        'host_rt', 'host_rt_deadline', 'worker_large',
    }
    steps = evidence.get('steps', {})
    failed = [name for name, status in steps.items() if status != 'PASS']
    if not required_steps <= steps.keys() or failed:
        detail = ', '.join(sorted((required_steps - steps.keys()) | set(failed)))
        raise ValueError(f'incomplete or failed qualification: {detail}')

    # Validate all repeated extended timing CSVs, event logs, matrices, and zero over_budget.
    timing_files(evidence, report_path.parent)

    ev_hashes = evidence.get('sha256', {})
    for art in QUAL_REQUIRED_ARTIFACTS:
        h = ev_hashes.get(art, '')
        if not re.fullmatch(r'[0-9a-f]{64}', h):
            raise ValueError(f'missing or invalid qualification artifact SHA-256: {art}')

    ev_alloc = evidence.get('elf_alloc_sha256', {})
    for art in QUAL_TO_DEB_ELF:
        h = ev_alloc.get(art, '')
        if not re.fullmatch(r'[0-9a-f]{64}', h):
            raise ValueError(f'missing or invalid qualification ELF alloc SHA-256: {art}')
    return evidence


def verify_deb_release(files, deb_dir, arch, report_path, deb_version=None):
    """Verify formal Debian packages, full-install archive, SHA-256 sums, ELF arch, and qualification evidence."""
    evidence = verify_qualification_report(files, arch, report_path)
    machine = ARCH_TO_MACHINE[arch]
    deb_dir = Path(deb_dir)
    ev_hashes = evidence['sha256']
    ev_alloc = evidence['elf_alloc_sha256']
    deb_to_qual = {deb_rel: qual_key for qual_key, deb_rel in QUAL_TO_DEB_ELF.items()}
    ev_deb_elfs = evidence.get('deb_elf_sha256')
    ev_deb_pkgs = evidence.get('deb_sha256')

    if deb_version is None:
        m = re.match(r'^resomatcha \(([^)]+)\)', files['debian/changelog'].decode('utf-8'))
        if not m:
            raise ValueError('cannot determine Debian version from debian/changelog')
        deb_version = m.group(1)
    if deb_version.partition('-')[0] != LABEL.partition('-')[0]:
        raise ValueError(f'Debian upstream version mismatch: {deb_version} vs {LABEL}')

    # Reject unqualified archives inside a formal release directory.
    if list(deb_dir.glob('*-unqualified.tar.gz')):
        raise ValueError('unqualified verification tarball present in formal release directory')

    seen_files = {}
    deb_paths = {}
    for pkg, required_paths in DEB_EXPECTED_FILES.items():
        deb_name = f'{pkg}_{deb_version}_{arch}.deb'
        deb_path = deb_dir / deb_name
        if not deb_path.is_file() or deb_path.is_symlink():
            raise ValueError(f'missing package: {deb_name}')
        deb_paths[deb_name] = deb_path
        ctrl, conffiles, members = parse_deb(deb_path)
        if ctrl.get('Package') != pkg or ctrl.get('Version') != deb_version or ctrl.get('Architecture') != arch:
            raise ValueError(f'package metadata mismatch in {deb_name}: {ctrl}')
        depends = ctrl.get('Depends', '')
        if FORBIDDEN_DEB_DEPENDS.search(depends):
            raise ValueError(f'forbidden runtime dependency in {deb_name}: {depends}')
        if pkg == 'resomatcha-studio':
            if f'resomatcha-tools (= {deb_version})' not in depends:
                raise ValueError(f'resomatcha-studio missing exact resomatcha-tools dependency: {depends}')
            if 'adduser' not in depends:
                raise ValueError(f'resomatcha-studio missing adduser dependency: {depends}')
            for dis in ('resomatcha-lv2', 'resomatcha-pipedal', 'sudo', 'alsa-utils'):
                if dis in depends:
                    raise ValueError(f'resomatcha-studio must not depend on {dis}: {depends}')
            if '/etc/resomatcha/studio.conf' not in conffiles:
                raise ValueError('etc/resomatcha/studio.conf not registered in conffiles')
        elif pkg == 'resomatcha-pipedal':
            if f'resomatcha-studio (= {deb_version})' not in depends:
                raise ValueError(f'resomatcha-pipedal missing exact resomatcha-studio dependency: {depends}')
            for req in ('sudo', 'alsa-utils'):
                if req not in depends:
                    raise ValueError(f'resomatcha-pipedal missing required dependency {req}: {depends}')
            if 'resomatcha-lv2' in depends:
                raise ValueError(f'resomatcha-pipedal must not depend on resomatcha-lv2: {depends}')
            if '/etc/sudoers.d/resomatcha-studio' in conffiles or 'etc/sudoers.d/resomatcha-studio' in members:
                raise ValueError('resomatcha-pipedal must not ship /etc/sudoers.d/resomatcha-studio as a dpkg conffile')

        missing = required_paths - members.keys()
        if missing:
            raise ValueError(f'missing required files in {deb_name}: {sorted(missing)}')

        for rel, (mode, payload) in members.items():
            if 'resomatcha-setup' in rel:
                raise ValueError(f'retired resomatcha-setup artifact found in {deb_name}: {rel}')
            if rel in RETIRED_DEB_FILES:
                raise ValueError(f'retired legacy CLI artifact found in {deb_name}: {rel}')
            if any(tok in rel for tok in ('studio-service.sh', 'uninstall.sh', 'studio-conf.sh', 'deploy/lib')):
                raise ValueError(f'source-only deploy helper found in {deb_name}: {rel}')
            if PRIVATE.search(rel):
                raise ValueError(f'private or forbidden path in {deb_name}: {rel}')
            if rel in seen_files:
                raise ValueError(f'file overlap between {seen_files[rel]} and {pkg}: {rel}')
            seen_files[rel] = pkg
            if rel in DEB_ELF_EXECUTABLES:
                check_elf(rel, payload, mode, machine, require_exec=True)
            elif rel in DEB_ELF_MODULES:
                check_elf(rel, payload, mode, machine, require_exec=False)

            if rel in deb_to_qual:
                qual_key = deb_to_qual[rel]
                raw_h = digest(payload)
                alloc_h = elf_alloc_digest(payload)
                if raw_h != ev_hashes[qual_key] and alloc_h != ev_alloc[qual_key]:
                    raise ValueError(
                        f'distributed ELF binary {rel} in {deb_name} does not match qualified {qual_key} '
                        f'(alloc {alloc_h} != {ev_alloc[qual_key]})'
                    )
                if ev_deb_elfs is not None and ev_deb_elfs.get(rel) != raw_h:
                    raise ValueError(f'distributed ELF {rel} in {deb_name} differs from qualification deb_elf_sha256')
            elif rel in DEB_STATIC_SOURCE_MAP:
                src_key = DEB_STATIC_SOURCE_MAP[rel]
                if payload != files[src_key]:
                    raise ValueError(f'stale or modified packaged file in {deb_name}: {rel} != {src_key}')
                if rel in ('usr/lib/lv2/ResoMatcha.lv2/manifest.ttl', 'usr/lib/lv2/ResoMatcha.lv2/plugin.ttl'):
                    ttl_name = Path(rel).name
                    if digest(payload) != ev_hashes['ResoMatcha.lv2/' + ttl_name]:
                        raise ValueError(f'LV2 metadata digest differs from qualification report: {rel}')
            elif rel == 'usr/libexec/resomatcha/resomatcha-audio-ctl':
                check_text(rel, payload)
                if payload != files['tools/resomatcha-audio-ctl']:
                    raise ValueError(f'stale or modified audio helper in {deb_name}: {rel}')
            elif rel.endswith(('.conf', '.service', '.ttl', '.sudoers')):
                check_text(rel, payload)
                if b'/opt/resomatcha' in payload:
                    raise ValueError(f'legacy /opt/resomatcha path found in {deb_name}: {rel}')

    # Verify formal full-install tarball and SHA256SUMS if present.
    tar_name = f'{STEM}-debian13-{arch}.tar.gz'
    tar_path = deb_dir / tar_name
    if not tar_path.is_file() or tar_path.is_symlink():
        raise ValueError(f'missing formal full-install archive: {tar_name}')
    expected_prefix = f'{STEM}-debian13-{arch}/'
    with tarfile.open(tar_path, 'r:gz') as tf:
        tar_members = {m.name: tf.extractfile(m).read() for m in tf.getmembers() if m.isfile()}
    internal_sums_key = expected_prefix + 'SHA256SUMS'
    if internal_sums_key not in tar_members:
        raise ValueError(f'missing internal SHA256SUMS in {tar_name}')
    expected_tar_keys = {expected_prefix + name for name in deb_paths} | {internal_sums_key}
    if set(tar_members.keys()) != expected_tar_keys:
        raise ValueError(f'unexpected members in {tar_name}: {sorted(tar_members.keys())}')
    internal_sums = {}
    for line in tar_members[internal_sums_key].decode('utf-8').splitlines():
        if not line.strip():
            continue
        h, fname = line.split(None, 1)
        internal_sums[fname.strip()] = h.strip()
    for deb_name, deb_path in deb_paths.items():
        deb_bytes = deb_path.read_bytes()
        if tar_members[expected_prefix + deb_name] != deb_bytes:
            raise ValueError(f'archive member differs from standalone deb: {deb_name}')
        if internal_sums.get(deb_name) != digest(deb_bytes):
            raise ValueError(f'internal SHA256SUMS mismatch for {deb_name}')

    sums_path = deb_dir / 'SHA256SUMS'
    if not sums_path.is_file():
        raise ValueError(f'missing SHA256SUMS in {deb_dir}')
    outer_sums = {}
    for line in sums_path.read_text().splitlines():
        if not line.strip():
            continue
        h, fname = line.split(None, 1)
        outer_sums[fname.strip()] = h.strip()
    for name in list(deb_paths.keys()) + [tar_name]:
        actual_hash = digest((deb_dir / name).read_bytes())
        if outer_sums.get(name) != actual_hash:
            raise ValueError(f'SHA256SUMS mismatch for {name}')
    if ev_deb_pkgs is not None:
        if set(ev_deb_pkgs.keys()) != set(deb_paths.keys()):
            raise ValueError(f'qualification deb_sha256 package list mismatch: {sorted(ev_deb_pkgs.keys())}')
        for name, deb_path in deb_paths.items():
            if ev_deb_pkgs.get(name) != digest(deb_path.read_bytes()):
                raise ValueError(f'package {name} differs from qualification deb_sha256')
    return {
        'arch': arch,
        'version': deb_version,
        'source_sha256': evidence['source_sha256'],
        'packages': sorted(deb_paths.keys()),
        'tarball': tar_name,
    }


def archive_source(files):
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, 'w') as out:
        for name, data in sorted(files.items()):
            entry = zipfile.ZipInfo('resomatcha/' + name)
            mode = 0o755 if name == 'tools/resomatcha-audio-ctl' or data.startswith(b'#!') else 0o644
            entry.external_attr = (0o100000 | mode) << 16
            out.writestr(entry, data, compress_type=zipfile.ZIP_DEFLATED)
    # Reopen the finished container, including compressed members.
    buf.seek(0)
    with zipfile.ZipFile(buf) as src:
        actual = [(m.filename, src.read(m)) for m in src.infolist()]
    if actual != [('resomatcha/' + k, v) for k, v in sorted(files.items())]:
        raise ValueError('archive content mismatch')
    return buf.getvalue()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=Path, help='fresh directory for source ZIP and SHA256SUMS')
    parser.add_argument('--verify-deb-release', type=Path, help='directory containing formal .deb packages and tarball')
    parser.add_argument('--check-report', type=Path, help='validate qualification report.json against current source tree and arch')
    parser.add_argument('--arch', choices=('amd64', 'arm64'), help='target Debian architecture for --verify-deb-release or --check-report')
    parser.add_argument('--report', type=Path, help='qualification report.json for --verify-deb-release')
    args = parser.parse_args()

    if not args.output and not args.verify_deb_release and not args.check_report:
        parser.error('specify --output, --verify-deb-release, and/or --check-report')
    if args.verify_deb_release and (not args.arch or not args.report):
        parser.error('--verify-deb-release requires --arch and --report')
    if args.check_report and not args.arch:
        parser.error('--check-report requires --arch')

    files = source()
    if args.check_report:
        ev = verify_qualification_report(files, args.arch, args.check_report)
        print(f"Verified qualification report ({args.arch}, source {ev['source_sha256'][:12]})")
    if args.verify_deb_release:
        summary = verify_deb_release(files, args.verify_deb_release, args.arch, args.report)
        print(f"Verified formal Debian release ({summary['arch']} {summary['version']}): {summary['tarball']}")

    if args.output:
        packages = {STEM + '-source.zip': archive_source(files)}
        sums = ''.join(f'{digest(data)}  {name}\n' for name, data in packages.items())
        packages[STEM + '-SHA256SUMS.txt'] = sums.encode()
        args.output.mkdir(parents=True, exist_ok=True)
        if any((args.output / name).exists() for name in packages):
            parser.error('output already exists, choose a fresh directory')
        for name, data in packages.items():
            with (args.output / name).open('xb') as dest:
                dest.write(data)
        print(sums, end='')


if __name__ == '__main__':
    main()
