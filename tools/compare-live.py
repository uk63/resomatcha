#!/usr/bin/env python3
"""Summarize local Studio live evidence archives without extracting them."""
import argparse
import csv
import io
import json
import math
import tarfile


def summary(filename):
    data = {}
    with tarfile.open(filename, 'r|gz') as tar:
        for member in tar:
            if member.name not in ('samples.csv','report.json') or member.name in data:
                raise ValueError('unexpected or duplicate entry')
            if not member.isfile() or not 0 < member.size <= 4*1024*1024:
                raise ValueError('invalid member')
            data[member.name] = tar.extractfile(member).read().decode()
    report = json.loads(data['report.json'])
    params = report['declared']
    rows = list(csv.DictReader(io.StringIO(data['samples.csv'])))
    if len(rows) != report['samples']:
        raise ValueError('sample count mismatch')
    total = duration = 0
    for prev, row in zip(rows, rows[1:]):
        dt = float(row['elapsed_s']) - float(prev['elapsed_s'])
        pct = float(row['pipedald_pct_one_core'])
        if not math.isfinite(dt+pct) or dt <= 0 or pct < 0:
            raise ValueError('invalid sample')
        total += pct*dt
        duration += dt
    journal = report.get('journal',{})
    cfg = journal.get('settings',{})
    observed = 'unknown'
    if cfg.get('state') == 'running':
        observed = f"{cfg['rate']}/{cfg['frames']}x{cfg['periods']}"
    return [params['chain'],f"{params['rate']}/{params['frames']}",observed,
            round(report['duration_s'],1),round(total/duration,2) if duration else None,
            report['xruns_delta'],journal.get('recoveries'),report['observation']]


if __name__ == '__main__':
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument('archives',nargs='+')
    print('chain declared_Hz/frames journal_Hz/framesxperiods seconds CPU% manual_delta log_recoveries observation')
    for path in ap.parse_args().archives:
        try:
            print(*('?' if x is None else x for x in summary(path)))
        except (ValueError, KeyError, OSError, tarfile.TarError, TypeError, AttributeError, csv.Error) as exc:
            ap.error(f'{path}: {exc}')
