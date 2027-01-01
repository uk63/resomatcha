"""Check the regularized CLI response on weak bands and near-null profiles."""
import pathlib, subprocess, sys, tempfile
import numpy as np
from scipy.io import wavfile
cli = sys.argv[1]
with tempfile.TemporaryDirectory() as tmp:
    p=pathlib.Path(tmp); f=np.arange(83,24001); a=np.ones(len(f)); b=2*a
    a[(f>=2800)&(f<=3200)]=1e-3
    b[(f>=5800)&(f<=6200)]=2e-3
    a[f>=12000]*=1e-4; b[f>=12000]*=1e-4
    for path,mag in [(p/'s',a),(p/'t',b)]:
        with path.open('w') as out:
            out.write('GTP1 83 1 0.1\n'); np.savetxt(out,mag,fmt='%.17g')
    freq=np.unique(np.r_[np.geomspace(30,24000,384),1000,3000,6000,15000]); cols=[freq]
    for mode in ['enhanced','regularized']:
        (p/'out.wav').unlink(missing_ok=True)
        subprocess.run([cli,'ir',p/'s',p/'t','-o',p/'out.wav','--algorithm',mode,'--rate','48000',
                        '--weight','100','--regularization-floor','-40'],check=True)
        fs,h=wavfile.read(p/'out.wav'); assert fs==48000
        response=np.exp(-2j*np.pi*freq[:,None]*np.arange(len(h))/fs)@h.astype(float)
        cols.append(20*np.log10(np.maximum(1e-12,np.abs(response))))
    np.savetxt(p/'REGULARIZED_RESPONSE.csv',np.array(cols).T,delimiter=',',header='frequency_hz,enhanced_db,regularized_db',comments='',fmt='%.9g')
    assert np.isfinite(cols).all()
    # Apply the native regularized_matching limits to the serialized float WAV.
    healthy, source_null, target_null, weak = cols[2][np.searchsorted(freq, [1000, 3000, 6000, 15000])]
    assert 5.5 < healthy < 6.2
    assert abs(source_null) < 1 and abs(target_null) < 1 and abs(weak) < .1
    print('Regularized CLI response PASS')
