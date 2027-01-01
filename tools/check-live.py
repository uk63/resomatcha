#!/usr/bin/env python3
"""Read-only PiPedal observation. Audio settings and XRun counts are operator declarations."""
import argparse
import csv
from datetime import datetime, timezone
import json
import os
import re
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import time


def read(path):
    try:
        return Path(path).read_text().strip()
    except OSError:
        return None


def number(path, divisor):
    try:
        return round(int(read(path)) / divisor, 3)
    except (TypeError, ValueError):
        return None


def command(*args):
    try:
        return subprocess.check_output(args, stderr=subprocess.DEVNULL, text=True, timeout=3).strip()
    except (OSError, subprocess.SubprocessError):
        return None


def process(pid):
    # Fields 14, 15 and 22 after the final ')' in /proc/PID/stat.
    raw = read(f'/proc/{pid}/stat')
    if not raw:
        return None
    fields = raw.rsplit(')', 1)[-1].split()
    if len(fields) < 20 or fields[0] in ('Z', 'X'):
        return None
    return fields[19], int(fields[11]) + int(fields[12])


def ask(label, counter=False):
    if not sys.stdin.isatty():
        return None
    while True:
        try:
            value = input(label + ' [Enter = unknown] ').strip()
        except (EOFError, KeyboardInterrupt):
            return None
        if not value:
            return None
        if not counter:
            return value[:100]
        if value.isdecimal() and len(value) <= 18:
            return int(value)
        print('Enter a nonnegative integer or leave blank.')


def assess(before, after, status, seconds, audible):
    if status != 'complete':
        return 'INTERRUPTED', None
    delta = None if before is None or after is None or after < before else after - before
    if audible == 'yes' or delta:
        return 'ISSUE_OBSERVED', delta
    if delta is None:
        return ('COUNTER_RESET' if None not in (before, after) else 'XRUN_UNKNOWN'), None
    if seconds < 1800:
        return 'SHORT_RUN', delta
    return ('NO_ISSUE_REPORTED' if audible == 'no' else 'LISTENING_UNKNOWN'), delta


def identity(pid):
    comm = read(f'/proc/{pid}/comm')
    if comm in ('pipedald','ppdl_main'):
        return comm, True
    try:
        binary = Path(os.readlink(f'/proc/{pid}/exe')).name.removesuffix(' (deleted)')
    except OSError:
        binary = None
    try:
        with open(f'/proc/{pid}/cmdline','rb') as f:
            arg0 = os.fsdecode(f.read(4096).split(bytes(1),1)[0])
    except OSError:
        arg0 = ''
    return comm, binary == 'pipedald' or Path(arg0).name == 'pipedald'


def detect(explicit=None):
    if explicit is not None:
        if explicit <= 0:
            raise ValueError('--pid must be positive')
        pid, source = explicit, 'manual'
    else:
        raw = command('systemctl','show','pipedald.service','--no-pager',
                      '-p','LoadState','-p','ActiveState','-p','SubState','-p','MainPID')
        info = dict(line.split('=',1) for line in (raw or '').splitlines() if '=' in line)
        print('pipedald.service:', ' '.join((raw or 'systemctl unavailable or query failed').splitlines()))
        value = info.get('MainPID','')
        pid = int(value) if value.isdecimal() else 0
        source = 'systemd'
        if not pid or not identity(pid)[1]:
            matches = []
            for proc in Path('/proc').iterdir():
                if not proc.name.isdecimal():
                    continue
                candidate = int(proc.name)
                # Do not read command lines of unrelated processes.
                name = read(f'{proc}/comm')
                if name in ('pipedald','ppdl_main') and process(candidate):
                    matches.append(candidate)
            print('Visible pipedald PIDs:', matches)
            if len(matches) > 1:
                raise ValueError('Multiple candidates. Confirm the audio daemon and supply --pid PID.')
            if matches:
                pid, source = matches[0], 'proc'
            elif pid:
                name = read(f'/proc/{pid}/comm')
                raise ValueError(f'MainPID={pid}, comm={name!r}. Cannot verify pipedald. '
                                 'Check ps -p PID -o pid,comm and use --pid only after confirming.')
            elif info.get('ActiveState') in ('inactive','failed'):
                raise ValueError('Service inactive or failed. Check Studio capture and systemctl status pipedald.')
            else:
                raise ValueError('No visible daemon. Check service name, state and /proc access.')
    comm, verified = identity(pid)
    sample = process(pid)
    if not sample:
        try:
            Path(f'/proc/{pid}/stat').read_bytes()
        except OSError as exc:
            raise ValueError(f'Cannot read /proc/{pid}/stat: {exc.strerror}') from exc
        raise ValueError(f'PID {pid} exited or has invalid stat data.')
    if not verified and source != 'manual':
        raise ValueError('Daemon changed during detection. Retry.')
    print(f'PID={pid} comm={comm!r} source={source} stat=OK name_verified={verified}')
    if not verified:
        print('WARNING: manual PID unverified. Confirm this is the PiPedal audio daemon.')
    return pid, sample[0], source, verified


def journal(pid, initial, privileged):
    # Limit to this boot and daemon lifetime. Do not persist raw messages or device names.
    args = ['/usr/bin/journalctl', '-q', '-b', '-u', 'pipedald.service',
            '--no-pager', '-o', 'json', '-n', '2000']
    if privileged:
        args = ['/usr/bin/sudo', '--'] + args
    try:
        output = subprocess.check_output(args, timeout=60 if privileged else 6)
        cutoff = int(initial) * 1000000 // os.sysconf('SC_CLK_TCK')
        rows = []
        for line in output.splitlines():
            entry = json.loads(line)
            if str(entry.get('_PID')) != str(pid):
                continue
            stamp = int(entry['__MONOTONIC_TIMESTAMP'])
            if stamp >= cutoff:
                msg = entry.get('MESSAGE')
                rows.append((entry['__CURSOR'], stamp, msg if isinstance(msg,str) else ''))
        return rows
    except (OSError, subprocess.SubprocessError, KeyError, ValueError, TypeError, AttributeError):
        return []


def settings(rows):
    for _, _, msg in reversed(rows):
        if 'Audio thread terminated' in msg:
            return {'state':'stopped'}
        if 'Audio started.' in msg:
            m = re.search(r'Audio started\.\s+ALSA,.*?,\s*(\d+)\s*,\s*(\d+)\s*x\s*(\d+)\s*(?:,|$)', msg)
            if m:
                return dict(state='running',rate=int(m[1]),frames=int(m[2]),periods=int(m[3]))
            break
    return {'state':'unknown'}


def journal_summary(first, last, start, end):
    info = dict(settings=settings(first),coverage='unknown',recoveries=None,
                engine_events=None,reported_underrun_counts=[])
    if not first or not last:
        return info
    anchor = first[-1][0]
    index = next((i for i,row in enumerate(last) if row[0] == anchor),None)
    if index is None:
        info['coverage'] = 'cursor_lost'
        return info
    # Include changes between the initial snapshot and the first CPU sample.
    messages = [(ts,msg) for _,ts,msg in last[index+1:] if ts <= end]
    info['coverage'] = 'cursor_found'
    info['engine_events'] = sum('Audio started.' in m or 'Audio thread terminated' in m
                                for _,m in messages)
    info['recoveries'] = sum('Recovering from ALSA output underrun' in m
                             for t,m in messages if t >= start)
    for t,m in messages:
        match = re.search(r'Audio underrun count:\s*(\d{1,18})\b',m)
        if match and t >= start:
            info['reported_underrun_counts'].append(int(match[1]))
    return info


def review(result, info, verified, counter_source):
    if result == 'INTERRUPTED' or info['engine_events']:
        return 'INTERRUPTED'
    if info['recoveries'] or result == 'ISSUE_OBSERVED':
        return 'ISSUE_OBSERVED'
    if result == 'NO_ISSUE_REPORTED':
        if not verified:
            return 'UNVERIFIED_PROCESS'
        if info['coverage'] != 'cursor_found' or info['settings']['state'] != 'running':
            return 'JOURNAL_UNKNOWN'
        if not counter_source:
            return 'COUNTER_SOURCE_UNKNOWN'
        if info['reported_underrun_counts']:
            return 'CHECK_COUNTER_LOG'
    return result


def check_settings(cfg, rate, frames):
    if cfg['state'] == 'stopped':
        raise ValueError('Last audio event was a stop. Start audio in PiPedal and retry.')
    if cfg['state'] == 'running' and (cfg['rate'],cfg['frames']) != (rate,frames):
        raise ValueError(f'ALSA journal shows {cfg["rate"]} Hz / {cfg["frames"]} frames. '
                         'Check the active audio settings and retry.')


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument('--frames', type=int, choices=(32,64,128), required=False)
    ap.add_argument('--rate', type=int, choices=(44100,48000), default=48000)
    ap.add_argument('--chain', choices=('empty','resomatcha','resomatcha-nam','resomatcha-nam-cab'), required=False)
    ap.add_argument('--seconds', type=int, default=1800)
    ap.add_argument('--pid', type=int, help='override pipedald MainPID')
    ap.add_argument('--diagnose', action='store_true', help='show daemon detection only')
    ap.add_argument('--sudo-journal', action='store_true',
                    help='use sudo only for the two read-only journalctl queries')
    args = ap.parse_args()
    if not args.diagnose and (args.frames is None or args.chain is None):
        ap.error('measurement requires --frames and --chain')
    if not 1 <= args.seconds <= 86400:
        ap.error('duration must be 1..86400 seconds')
    try:
        pid, initial, source, verified = detect(args.pid)
    except ValueError as exc:
        print('Detection failed:',exc,file=sys.stderr)
        return 2
    if args.diagnose:
        cfg = settings(journal(pid,initial,args.sudo_journal))
        print('ALSA journal:',cfg)
        if cfg['state'] == 'unknown':
            print('No usable start record. Check journal access or try --sudo-journal.')
        return 0
    print('Confirm the active chain, sample rate and frames in PiPedal. No audio settings are changed.')
    meta = vars(args).copy()
    meta.pop('pid')
    meta['pipedal_version'] = ask('PiPedal version?')
    if args.chain in ('resomatcha-nam','resomatcha-nam-cab'):
        meta['nam_model'] = ask('NAM model label?')
    meta['counter_source'] = ask('Where do you read cumulative XRuns? Enter the actual screen or command, not the count')
    first = journal(pid,initial,args.sudo_journal)
    cfg = settings(first)
    print('ALSA journal:',cfg)
    try:
        check_settings(cfg,args.rate,args.frames)
    except ValueError as exc:
        ap.error(str(exc))
    if cfg['state'] == 'unknown':
        print('ALSA settings unverified. Check journal access and PiPedal settings.')
    out = Path(tempfile.mkdtemp(prefix='live-results-',dir='.'))
    print('Evidence directory:', out, flush=True)
    freq = '/sys/devices/system/cpu/cpu0/cpufreq/'
    report = dict(collector='1.0.0', detection=source, name_verified=verified, declared=meta, release_result='NOT_QUALIFIED',
                  governor=read(freq+'scaling_governor'), throttled_before=command('vcgencmd','get_throttled'))
    before = ask('XRun count before?', True)
    start_proc = process(pid)
    ticks = os.sysconf('SC_CLK_TCK')
    report['utc_start'] = datetime.now(timezone.utc).isoformat()
    start = time.monotonic()
    last_time, last_ticks = start, None
    status = 'complete'
    rows = []
    try:
        with (out/'samples.csv').open('w',newline='') as f:
            writer = csv.writer(f)
            writer.writerow(['elapsed_s','temp_c','cpu0_mhz','pipedald_pct_one_core'])
            while True:
                current = process(pid)
                now = time.monotonic()
                if not current or not start_proc or current[0] != initial or current[0] != start_proc[0]:
                    status = 'process_lost_or_replaced'
                    break
                elapsed = now-start
                cpu = None if last_ticks is None or now <= last_time else round(
                    (current[1]-last_ticks)*100/ticks/(now-last_time), 3)
                last_ticks, last_time = current[1], now
                row = [round(elapsed,3),number('/sys/class/thermal/thermal_zone0/temp',1000),
                       number(freq+'scaling_cur_freq',1000),cpu]
                rows.append(row)
                writer.writerow(row)
                f.flush()
                if elapsed >= args.seconds:
                    break
                if len(rows) % 12 == 1:
                    print(f'{elapsed:.0f}/{args.seconds}s  temp={row[1]} C  pipedald={cpu}%',flush=True)
                time.sleep(min(5.0,args.seconds-elapsed))
    except KeyboardInterrupt:
        status = 'interrupted'
    duration = time.monotonic()-start
    report['throttled_after'] = command('vcgencmd','get_throttled')
    print('Sampling ended:',status)
    after = ask('XRun count after?', True)
    last = journal(pid,initial,args.sudo_journal)
    info = journal_summary(first,last,round(start*1e6),round((start+duration)*1e6))
    print('Journal evidence:',info)
    if before is not None and after is not None and not meta['counter_source']:
        meta['counter_source'] = ask('Counter source missing. Which display supplied both counts? Leave blank if unknown')
    end_proc = process(pid)
    if status == 'complete' and (not end_proc or end_proc[0] != start_proc[0]):
        status = 'process_lost_or_replaced'
    audible = (ask('Audible dropout or glitch? yes/no') or '').lower()
    switches = ask('Number of completed preset switches?', True)
    if status == 'complete' and info['engine_events']:
        status = 'audio_engine_changed'
    result, delta = assess(before,after,status,duration,audible)
    result = review(result,info,verified,meta['counter_source'])
    report['journal'] = info
    if len(rows)>1 and rows[-1][0] > rows[0][0]:
        report['mean_cpu_pct_one_core'] = round(sum(
            r[3]*(r[0]-prev[0]) for prev,r in zip(rows,rows[1:]) if r[3] is not None
        )/(rows[-1][0]-rows[0][0]),3)
    report.update(status=status,duration_s=round(duration,3),samples=len(rows),
                  xruns_before=before,xruns_after=after,xruns_delta=delta,
                  audible_glitch=audible if audible in ('yes','no') else None,
                  preset_switches=switches,observation=result,
                  peak_sampled_temp_c=max((r[1] for r in rows if r[1] is not None),default=None),
                  peak_interval_cpu_pct_one_core=max((r[3] for r in rows if r[3] is not None),default=None))
    (out/'report.json').write_text(json.dumps(report,indent=2,ensure_ascii=False)+'\n')
    archive = out.with_suffix('.tar.gz')
    with tarfile.open(archive,'x:gz') as tar:
        for name in ('report.json','samples.csv'):
            item = tar.gettarinfo(str(out/name),arcname=name)
            item.uid = item.gid = 0
            item.uname = item.gname = ''
            with (out/name).open('rb') as f:
                tar.addfile(item,f)
    print(result,'XRun delta:',delta,'Evidence:',archive)
    return 0 if status == 'complete' and result != 'ISSUE_OBSERVED' else 1


if __name__ == '__main__':
    sys.exit(main())
