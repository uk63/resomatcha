#!/usr/bin/env python3
"""Synthetic regression for the public resomatcha ir CLI. Requires NumPy and SciPy."""
from pathlib import Path
import subprocess
import sys
import tempfile

import numpy as np
from scipy.io import wavfile


def check_reference(cli, directory, start, source, target, taps, energy, junction):
    directory = Path(directory)
    np.savetxt(directory / 's.txt', source)
    np.savetxt(directory / 't.txt', target)

    def render(name, gain):
        out = directory / name
        cmd = [cli, 'ir', directory / 's.txt', directory / 't.txt', '-o', out,
               '--algorithm', 'reference', '--rate', '48000',
               '--weight', '100', '--regularization-floor', '-40', '--gain-safety', 'raw']
        if gain == '1':
            cmd.append('--profile-gain')
        result = subprocess.run(cmd, check=True, capture_output=True, text=True)
        assert f'junction={junction} ' in result.stdout
        rate, h = wavfile.read(out)
        assert rate == 48000 and h.shape == (8192,) and np.isfinite(h).all()
        return h.astype(float)

    # Decimated taps and total energy measured with the 1.0.0 C++ DSP on these inputs.
    h = render('gain.wav', '1')
    np.testing.assert_allclose(h[[0, 1, 2, 8, 32, 128, 512, 2048]], taps, atol=2e-9, rtol=1e-6)
    np.testing.assert_allclose(h @ h, energy, rtol=1e-6)
    expected = render('unity.wav', '0') * (target[0] / source[0])
    assert np.linalg.norm(h - expected) / np.linalg.norm(h) < 1e-6
    # Smooth inputs should track the analytic ratio away from the band edges.
    freq = np.fft.rfftfreq(len(h), 1 / 48000)
    band = (freq >= 200) & (freq <= 8000)
    ratio = np.interp(freq[band], np.arange(start, 24001), target[1:] / source[1:])
    measured = abs(np.fft.rfft(h)[band]) * source[0] / target[0]
    assert np.max(abs(20 * np.log10(measured / ratio))) < 0.2


if __name__ == '__main__':
    cli = sys.argv[1]
    with tempfile.TemporaryDirectory() as tmp:
        p = Path(tmp)
        f = np.arange(83, 24001)
        s = np.r_[.1, 1 + np.exp(-((f - 3000) / 1200)**2)]
        t = np.r_[.2, .4 + 2 * np.exp(-((f - 1800) / 800)**2)]
        check_reference(cli, p, 83, s, t, [.642731369, .446962833, -.087534383, .129001036,
                                     .071149498, .000210027, 1.77065e-6, -6.51409e-9],
                        1.070014257, 171)
        subprocess.run([cli, 'ir', p/'s.txt', p/'s.txt', '-o', p/'id.wav', '--algorithm', 'enhanced', '--rate', '48000'], check=True)
        _, h = wavfile.read(p/'id.wav')
        assert abs(h[0]-1) < 1e-6 and max(abs(h[1:])) < 1e-6
