"""Reproduce the distributed examples numerically. Historical generator unknown."""
import argparse
import math
from pathlib import Path


def examples():
    header = 'GTP1 83 1 0.1\n'
    yield 'flat.gtprofile', header + '1\n' * 23918
    values = (0.6 + 1.8 * math.exp(-((hz - 2700) / 1050) ** 2)
              for hz in range(83, 24001))
    yield 'synthetic-resonance.gtprofile', header + ''.join(f'{v:.9g}\n' for v in values)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=Path, help='write to a new directory instead of checking')
    args = parser.parse_args()
    if args.output:
        args.output.mkdir(parents=True, exist_ok=False)
    for name, content in examples():
        data = content.encode('ascii')
        if args.output:
            (args.output / name).write_bytes(data)
        elif (Path(__file__).resolve().parents[1] / 'examples' / name).read_bytes() != data:
            raise SystemExit(f'example mismatch: {name}')
        print(name, 'OK')
