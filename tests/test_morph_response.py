#!/usr/bin/env python3
"""Independent frequency-response comparison using the generated float32 WAVs."""
import pathlib, subprocess, sys, tempfile
import numpy as np
from scipy.io import wavfile
root=pathlib.Path(__file__).resolve().parents[1]
cli = sys.argv[1]
with tempfile.TemporaryDirectory() as tmp:
    path=pathlib.Path(tmp)/'ir.wav'
    f=np.fft.rfftfreq(65536,1/48000)
    mask=(f>=83)&(f<=10000)
    def db(z):return 20*np.log10(np.maximum(abs(z),1e-12))
    for method in ('enhanced','reference'):
        h={}
        for w in (0,25,50,75,100):
            path.unlink(missing_ok=True)
            subprocess.run([cli,'ir',root/'examples/flat.gtprofile',root/'examples/synthetic-resonance.gtprofile',
                            '-o',path,'--algorithm',method,'--rate','48000','--weight',str(w)],
                           check=True,stdout=subprocess.DEVNULL)
            rate,ir=wavfile.read(path);assert rate==48000
            h[w]=np.fft.rfft(ir,n=65536)
        assert np.max(abs(h[0]-1))<1e-6
        ideal=.5*db(h[100]);blend=db(.5+.5*h[100]);morph=db(h[50]);e=(morph-ideal)[mask];b=(blend-ideal)[mask]
        print(method,'Morph RMS/max dB',np.sqrt(np.mean(e**2)),np.max(abs(e)),'Blend RMS/max dB',np.sqrt(np.mean(b**2)),np.max(abs(b)))
        assert np.max(abs(e))<.05 and np.max(abs(b))>.1
        if method=='enhanced':
            ff=30*(20000/30)**(np.arange(192)/192)
            np.savetxt(path.parent/'RESPONSE_EXAMPLE.csv',np.column_stack([ff,np.interp(ff,f,db(h[100])),np.interp(ff,f,blend),np.interp(ff,f,morph),np.interp(ff,f,ideal)]),delimiter=',',header='frequency_hz,full_db,blend_50_db,morph_50_db,ideal_50_db',comments='',fmt='%.8g')
