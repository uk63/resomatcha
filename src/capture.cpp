#include "capture.hpp"
#include <algorithm>
#include <cmath>
#include <complex>
#include <vector>
#include <array>
#include <set>
#include <filesystem>
#include <stdexcept>
#include <cstdlib>
#include <cstdio>
#include <unistd.h>
#include <cerrno>
#include <charconv>
namespace resomatcha {
void fft(std::vector<std::complex<double>>&,bool);
Vec spline(const Vec&,const Vec&,const Vec&,bool);
namespace {
constexpr unsigned N=65536; constexpr double pi=3.14159265358979323846, eps=2.22e-16;
using CV=std::vector<std::complex<double>>;
// Windowed sinc resampling, offline; analysis grid stays at 48 kHz.
Vec resample(const float* x,size_t n,double rate){
 if(rate==48000)return Vec(x,x+n);
 Vec y(size_t(std::floor(n*48000/rate))); double cutoff=std::min(1.,48000/rate)*.94;
 constexpr unsigned phases=1024;std::vector<std::array<double,32>> table(phases+1);for(unsigned phase=0;phase<=phases;++phase){double norm=0;for(int j=-15;j<=16;++j){double d=double(phase)/phases-j;if(std::abs(d)>=16)continue;double a=pi*d*cutoff;double w=cutoff*(std::abs(a)<1e-12?1.:std::sin(a)/a)*(.5+.5*std::cos(pi*d/16));table[phase][j+15]=w;norm+=w;}for(auto& w:table[phase])w/=norm;}
 for(size_t i=0;i<y.size();++i){double pos=i*rate/48000;long k=long(pos);auto& weights=table[unsigned(std::lround((pos-k)*phases))];double sum=0;for(long j=k-15;j<=k+16;++j)if(j>=0&&size_t(j)<n)sum+=weights[j-k+15]*x[j];y[i]=sum;}return y;
}
Vec spectrum(const Vec& x,long center,const Vec& window,bool reference=false,double* rawPeak=nullptr){CV a(N);double peak=0;for(unsigned i=0;i<N;++i){long j=center-N/2+i;double v=j>=0&&size_t(j)<x.size()?x[j]:0;peak=std::max(peak,reference?v:std::abs(v));a[i]=v*window[i];}if(rawPeak)*rawPeak=peak;if(peak<1e-6)return {};fft(a,false);Vec z(N/2+1);for(unsigned i=0;i<z.size();++i)z[i]=std::abs(a[i])/peak;return z;}
// Estimate local noise power per unit window energy using the first 200 ms.
// 4096-sample Hann windows, 50% overlap; max of adjacent bins is conservative
// for stationary tonal interference and coarse frequency resolution.
constexpr unsigned noiseN=4096;
Vec noise_power(const Vec& x){
 Vec noise(noiseN/2+1),w(noiseN);double energy=0;unsigned frames=0;
 for(unsigned i=0;i<noiseN;++i){w[i]=.5-.5*std::cos(2*pi*i/(noiseN-1));energy+=w[i]*w[i];}
 for(unsigned off=0;off+noiseN<=9600;off+=noiseN/2){CV a(noiseN);for(unsigned i=0;i<noiseN;++i)a[i]=x[off+i]*w[i];fft(a,false);for(unsigned k=0;k<noise.size();++k)noise[k]+=std::norm(a[k])/energy;++frames;}
 for(auto& v:noise)v/=frames;return noise;
}
double local_noise_power(const Vec& noise,unsigned k){unsigned b=unsigned(std::lround(double(k)*noiseN/N));unsigned l=b>2?b-2:0,u=std::min(unsigned(noise.size()-1),b+2);return *std::max_element(noise.begin()+l,noise.begin()+u+1);}
unsigned pitch(const Vec& z,unsigned minHz=55){if(z.empty())return 0;double mx=*std::max_element(z.begin(),z.end());if(mx<=0)return 0;std::set<unsigned> ks;for(unsigned k=minHz*N/48000;k<4000*N/48000;++k)if(z[k]>mx*.025&&z[k]>z[k-1]&&z[k]>=z[k+1])for(unsigned h=1;h<=4;++h){unsigned j=unsigned(std::lround(double(k)/h));if(j>=minHz*N/48000&&j<=800*N/48000)ks.insert(j);}double best=0;unsigned bin=0;for(auto k:ks){double a[8],score=0,m=0;for(unsigned h=1;h<=8;++h){unsigned j=k*h;a[h-1]=*std::max_element(z.begin()+j-3,z.begin()+j+4);m=std::max(m,a[h-1]);score+=a[h-1]/std::sqrt(double(h));}score*=.35+.65*std::min(1.,a[0]/m*4);if(score>best){best=score;bin=k;}}return bin;}
// Reference-inspired positive-peak detection with independent nonmaximum suppression.
std::vector<size_t> reference_peaks(const Vec& x){
 constexpr size_t window=24000,hop=12000,gap=67680;
 double peak=*std::max_element(x.begin(),x.end());std::vector<size_t> c,r;
 if(peak<=0)return r;
 for(size_t i=0;i+window<=x.size();i+=hop){auto p=std::max_element(x.begin()+i,x.begin()+i+window);if(*p>=.1*peak)c.push_back(p-x.begin());}
 std::sort(c.begin(),c.end(),[&](size_t a,size_t b){return x[a]==x[b]?a<b:x[a]>x[b];});
 for(auto k:c){if(std::none_of(r.begin(),r.end(),[&](size_t j){return (k>j?k-j:j-k)<gap;}))r.push_back(k);if(r.size()==36)break;}
 std::sort(r.begin(),r.end());return r;
}
unsigned reference_pitch(const Vec& z){
 if(z.empty())return 0;double mx=*std::max_element(z.begin(),z.end());if(mx<=0)return 0;
 unsigned best=0;double scoreBest=0;
 for(unsigned k=55*N/48000;k<=800*N/48000;++k){if(z[k]<.2*mx||z[k]<z[k-1]||z[k]<z[k+1])continue;double score=0;
  for(unsigned h=1;h<=8;++h){unsigned j=k*h;score+=*std::max_element(z.begin()+j-10,z.begin()+j+11);}
  if(score>scoreBest){scoreBest=score;best=k;}
 }return best;
}
// Shape-preserving cubic Hermite interpolation of positive harmonic amplitudes.
Vec slopes(const Vec& f,const Vec& a){size_t n=f.size();Vec d(n-1),h(n-1),s(n);for(size_t i=0;i+1<n;++i){h[i]=f[i+1]-f[i];d[i]=(a[i+1]-a[i])/h[i];}for(size_t i=1;i+1<n;++i)if(d[i-1]*d[i]>0){double w1=2*h[i]+h[i-1],w2=h[i]+2*h[i-1];s[i]=(w1+w2)/(w1/d[i-1]+w2/d[i]);}auto edge=[](double h0,double h1,double d0,double d1){double v=((2*h0+h1)*d0-h0*d1)/(h0+h1);if(v*d0<=0)return 0.;if(d0*d1<0&&std::abs(v)>3*std::abs(d0))return 3*d0;return v;};s[0]=edge(h[0],h[1],d[0],d[1]);s[n-1]=edge(h[n-2],h[n-3],d[n-2],d[n-3]);return s;}
}
static CaptureResult analyze(const float* audio,size_t count,double rate,int expectedMidi,bool reference=false,double harmonicSnrDb=0,unsigned instrument=0){CaptureResult r;if(instrument>=instruments.size()||(reference&&instrument))return r;const auto& spec=instruments[instrument];const unsigned start=spec.start;const unsigned minBand=instrument&&spec.bass()?300:1000;const bool aware=harmonicSnrDb!=0;if(aware&&(!std::isfinite(harmonicSnrDb)||harmonicSnrDb<18||harmonicSnrDb>36||reference))return r; if(reference&&rate!=48000){r.error=CaptureInternal;return r;} if(!audio||!std::isfinite(rate)||rate<44100||rate>48000||count<rate*2||count>rate*81){r.error=CaptureTooShort;return r;}size_t clips=0;for(size_t i=0;i<count;++i){if(!std::isfinite(audio[i])){r.error=CaptureInternal;return r;}double a=std::abs(audio[i]);r.peak=std::max(r.peak,a);clips+=a>=.999;}if(clips>0){r.error=CaptureClipped;return r;}if(r.peak<.001){r.error=CaptureTooShort;return r;}
 Vec x=resample(audio,count,rate),window(N);for(unsigned i=0;i<N;++i)window[i]=.54-.46*std::cos(2*pi*i/(N-1));constexpr unsigned hop=480;Vec flux(x.size()/hop),rms(flux.size());for(size_t i=0;i<rms.size();++i){double ss=0;for(unsigned j=0;j<hop;++j)ss+=x[i*hop+j]*x[i*hop+j];rms[i]=std::sqrt(ss/hop);flux[i]=std::max(0.,rms[i]-(i>=8?rms[i-8]:0));}if(instrument&&spec.bass()){Vec smooth(rms.size());for(size_t i=0;i<rms.size();++i){size_t lo=i>3?i-3:0,hi=std::min(rms.size(),i+4);double sum=0;for(size_t j=lo;j<hi;++j)sum+=rms[j]*rms[j];smooth[i]=std::sqrt(sum/(hi-lo));}for(size_t i=0;i<rms.size();++i)flux[i]=std::max(0.,smooth[i]-(i>=8?smooth[i-8]:0));}if(flux.empty()){r.error=CaptureTooShort;return r;}double th=*std::max_element(flux.begin(),flux.end())*.12;std::vector<size_t> peaks;for(size_t i=0;i<flux.size();++i)if(flux[i]>std::max(th,1e-5)&&(i==0||flux[i]>flux[i-1])&&(i+1==flux.size()||flux[i]>=flux[i+1]))peaks.push_back(i);std::sort(peaks.begin(),peaks.end(),[&](size_t a,size_t b){return flux[a]>flux[b];});std::vector<size_t> notes;for(auto i:peaks){if(aware&&i<20)continue;bool ok=true;for(auto j:notes)if(std::abs(long(i)-long(j))<(expectedMidi>=0?35:140)){ok=false;break;}if(ok)notes.push_back(i);if(notes.size()==36)break;}std::sort(notes.begin(),notes.end());
 std::vector<size_t> anchors; if(reference)anchors=reference_peaks(x);else for(auto i:notes)anchors.push_back(i*hop);
 Vec noise;double windowEnergy=0,noiseRatio=0;
 if(aware){
  r.noiseStatus=2;
  // A quiet 200 ms lead-in and at least 300 ms before first accepted attack.
  // This cannot prove the player was silent, but rejects obvious contamination.
  double lead=*std::max_element(rms.begin(),rms.begin()+20),loud=*std::max_element(rms.begin(),rms.end());
  if(anchors.empty()||anchors.front()<14400||lead>loud*.25){r.error=CaptureNotes;return r;}
  noise=noise_power(x);for(double v:window)windowEnergy+=v*v;noiseRatio=std::pow(10.,harmonicSnrDb/10.);r.noiseStatus=1;
 }
 // Diagnostic only: compare initial 100 ms of silence with 200 ms near first detected attack.
 // Require at least 200 ms before the detected attack. Unknown is -121, not a noiseless recording.
 if(!anchors.empty()&&anchors.front()>=9600&&anchors.front()+9600<=x.size()){
  auto rms_range=[&](size_t begin,size_t len){double ss=0;for(size_t i=begin;i<begin+len;++i)ss+=x[i]*x[i];return std::sqrt(ss/len);};
  double noise=rms_range(0,4800),signal=rms_range(anchors.front(),9600);
  r.noiseDb=std::clamp(20*std::log10(std::max(noise,1e-6)),-120.,12.);
  r.snrDb=std::clamp(20*std::log10(std::max(signal,1e-6)/std::max(noise,1e-6)),-120.,120.);
 }
 if(expectedMidi>=0&&notes.size()!=1){r.error=notes.empty()?CaptureNotes:CaptureMultiple;return r;}
 // No extrapolated high-frequency data; 44.1k recording limited to 20 kHz.
 unsigned top=reference?23998:rate==48000?24000:20000;Vec sum(top-start+1),m2(top-start+1);std::vector<unsigned> hits(sum.size());double volume=0;std::set<int> unique;
 for(size_t i:anchors){long onset=long(i);if(size_t(onset)+size_t(1.2*48000)>x.size())continue;unsigned k0=reference?reference_pitch(spectrum(x,onset,window,true)):pitch(spectrum(x,onset+9600,window),instrument&&spec.bass()?25:55);if(!k0)continue;double f0=double(k0)*48000/N;r.midi=int(std::lround(69+12*std::log2(f0/440)));if(expectedMidi>=0&&std::abs(69+12*std::log2(f0/440)-expectedMidi)>.45){r.error=CapturePitch;return r;}unsigned harmonics=unsigned((top-.4*f0)/f0);if(harmonics<3)continue;Vec a(harmonics),f(harmonics);std::vector<unsigned> votes(aware?harmonics:0);unsigned frames=0;for(unsigned frame=0;frame<6;++frame){double rawPeak=0;auto z=spectrum(x,onset+frame*4800,window,reference,aware?&rawPeak:nullptr);if(z.empty())continue;++frames;for(unsigned h=1;h<=harmonics;++h){unsigned l=std::max(1u,unsigned(std::ceil((h-.4)*k0))),u=std::min(unsigned(z.size()-1),unsigned(std::floor((h+.4)*k0)));if(aware){unsigned width=std::max(4u,unsigned(std::ceil(.025*h*k0)));l=std::max(l,h*k0>width?h*k0-width:1u);u=std::min(u,h*k0+width);if(l>u)continue;}
 auto it=std::max_element(z.begin()+l,z.begin()+u+1);
 if(aware){unsigned k=unsigned(it-z.begin());double raw=*it*rawPeak;double power=raw*raw/windowEnergy;double base=*std::max_element(z.begin()+std::max(1u,k0-4),z.begin()+k0+5);if(k==0||k+1>=z.size()||*it<z[k-1]||*it<z[k+1]||*it<base*.001||power<noiseRatio*std::max(1e-30,local_noise_power(noise,k)))continue;++votes[h-1];}
 a[h-1]+=*it;f[h-1]+=double(it-z.begin())*48000/N;}}
 if(frames<(reference||aware?6u:3u))continue;
 std::vector<unsigned> orders;
 if(aware){
  // Preserve measured support. Stop after three missing harmonic orders;
  // retain shorter gaps as zero-observation intervals, not physical zeros.
  Vec fa,aa;unsigned previous=0;
  for(unsigned h=0;h<harmonics;++h){if(votes[h]<4)continue;if((fa.empty()&&h!=0)||(!fa.empty()&&h-previous>3))break;fa.push_back(f[h]/votes[h]);aa.push_back(a[h]/votes[h]);orders.push_back(h);previous=h;}
  if(fa.size()<3||fa.back()<minBand)continue;f=std::move(fa);a=std::move(aa);
 }else for(unsigned h=0;h<harmonics;++h){a[h]/=frames;f[h]/=frames;}if(reference){
 Vec q;for(unsigned hz=start;hz<=top&&hz<=f.back();++hz)q.push_back(std::max(double(hz),f.front()));
 if(f.size()<4||q.size()<10000-82)continue;auto env=spline(f,a,q,true);
 for(size_t k=0;k<env.size();++k){double v=env[k];if(!std::isfinite(v)||v>1e12)throw std::runtime_error("invalid reference spectrum");double d=v-sum[k];sum[k]+=d/++hits[k];m2[k]+=d*(v-sum[k]);}
 }else{f.insert(f.begin(),{f[0]*.1,f[0]*.9});a.insert(a.begin(),{a[0],a[0]});auto s=slopes(f,a);size_t j=0;for(unsigned hz=start;hz<=top&&hz<=f.back();++hz){while(j+2<f.size()&&hz>f[j+1])++j;if(aware&&j>=2&&orders[j-1]>orders[j-2]+1&&hz>f[j]+1&&hz<f[j+1]-1)continue;double h=f[j+1]-f[j],t=std::clamp((hz-f[j])/h,0.,1.),t2=t*t,t3=t2*t;double v=(2*t3-3*t2+1)*a[j]+(t3-2*t2+t)*h*s[j]+(-2*t3+3*t2)*a[j+1]+(t3-t2)*h*s[j+1];size_t k=hz-start;v=std::max(eps,v);double d=v-sum[k];sum[k]+=d/++hits[k];m2[k]+=d*(v-sum[k]);}}double level=0;for(long j=onset;j<onset+24000;++j)level+=std::abs(x[j]);volume+=reference?std::abs(x[onset]):level/24000;++r.notes;unique.insert(int(std::lround(69+12*std::log2(f0/440))));}
 r.unique=unique.size();r.quality=std::min(100u,r.unique*100/spec.unique());if(r.notes<(expectedMidi>=0?1u:10u)||r.unique<(expectedMidi>=0?1u:5u)||volume<=0||(aware?std::none_of(hits.begin()+minBand-start,hits.end(),[](unsigned n){return n>0;}):hits[10000-start]==0)){if(aware)r.noiseStatus=3;r.error=CaptureNotes;return r;} // trim unobserved tail, do not encode it as a deep notch
 if(reference){for(size_t k=0;k<sum.size();++k)if(!hits[k])sum[k]=eps;r.profile={volume/r.notes,std::move(sum),83,1};r.error=CaptureOK;return r;}
 while(!hits.empty()&&!hits.back()){hits.pop_back();sum.pop_back();m2.pop_back();}r.profile={volume/r.notes,std::move(sum),double(start),1,r.notes,std::move(hits),std::move(m2)};validate_statistics(r.profile);r.error=CaptureOK;return r;
}
CaptureResult capture(const float* audio,size_t count,double rate,double harmonicSnrDb,unsigned instrument){return analyze(audio,count,rate,-1,false,harmonicSnrDb,instrument);}
CaptureResult capture_reference(const float* audio,size_t count,double rate){return analyze(audio,count,rate,-1,true);}
CaptureResult capture_note(const float* audio,size_t count,double rate,int expectedMidi,double harmonicSnrDb,unsigned instrument){if(instrument>=instruments.size())return {};const auto& spec=instruments[instrument];bool valid=false;for(unsigned i=0;i<spec.count();++i)valid|=spec.midi(i)==expectedMidi;if(!valid)return {};return analyze(audio,count,rate,expectedMidi,false,harmonicSnrDb,instrument);}
CaptureResult combine_instrument_notes(const CaptureResult* notes,size_t count,unsigned instrument){
 CaptureResult r;std::set<int> pitches;if(!notes||instrument>=instruments.size())return r;const auto& spec=instruments[instrument];if(count!=spec.count())return r;
 for(unsigned i=0;i<count;++i){const auto& n=notes[i];if(n.error!=CaptureOK||n.notes!=1||n.midi!=spec.midi(i)||n.profile.start!=spec.start||n.profile.mag.empty())return r;
  accumulate(r.profile,n.profile);r.peak=std::max(r.peak,n.peak);pitches.insert(n.midi);++r.notes;
 }
 r.unique=pitches.size();r.quality=std::min(100u,r.unique*100/spec.unique());r.error=CaptureOK;return r;
}
CaptureResult combine_notes(const std::array<CaptureResult,36>& notes){return combine_instrument_notes(notes.data(),notes.size(),0);}
// A display name is a filename component, never a path.
bool valid_capture_name(const char* s,size_t n) noexcept {
 if(n>96 || (n && (s[0]==' ' || s[n-1]==' ' || s[0]=='.' || s[n-1]=='.')))return false;
 for(size_t i=0;i<n;){unsigned c=(unsigned char)s[i++];if(c<128){if(c<32||c==127||c=='/'||c=='\\'||c==':'||c=='*'||c=='?'||c=='"'||c=='<'||c=='>'||c=='|')return false;continue;}
 unsigned count=0, cp=0, minimum=0;if(c>=0xc2&&c<=0xdf){count=1;cp=c&31;minimum=128;}else if(c>=0xe0&&c<=0xef){count=2;cp=c&15;minimum=2048;}else if(c>=0xf0&&c<=0xf4){count=3;cp=c&7;minimum=65536;}else return false;
 if(n-i<count)return false;while(count--){unsigned b=(unsigned char)s[i++];if((b&192)!=128)return false;cp=(cp<<6)|(b&63);}if(cp<minimum||cp>0x10ffff||(cp>=0xd800&&cp<=0xdfff)||(cp>=0x80&&cp<=0x9f)||(cp>=0x202a&&cp<=0x202e)||(cp>=0x2066&&cp<=0x2069))return false;
 }return true;
}
namespace {
void validate_capture_output(const Profile& p,const std::string& name,unsigned pickup,const GuidedProfiles* positions,unsigned instrument){
 if(instrument>=instruments.size())throw std::runtime_error("invalid instrument");
 validate_statistics(p);validate_metadata(p.metadata);if(p.metadata.method&&(p.metadata.instrument!=instrument||p.metadata.pickup!=pickup||p.start!=instruments[instrument].start||p.step!=1||(p.metadata.method==1)!=bool(p.observations)||(positions&&(instrument||p.metadata.method!=1))))throw std::runtime_error("capture metadata mismatch");
 if(positions)aggregate_guided(*positions);
 else if(p.positioned)throw std::runtime_error("positional data required");
 if(!valid_capture_name(name.data(),name.size())||pickup>5||instrument>=instruments.size())throw std::runtime_error("invalid capture label");
 }
// Same serializer and atomic no-clobber publication for LV2 and offline capture.
std::string publish_capture(const Profile& p,const GuidedProfiles* positions,std::string file,std::string final,int suffix){
 int fd=mkstemps(file.data(),suffix);if(fd<0)throw std::runtime_error("cannot create capture");FILE* out=fdopen(fd,"w");if(!out){close(fd);unlink(file.c_str());throw std::runtime_error("cannot open capture");}bool ok=true;auto number=[&](double value,int sep='\n'){char b[64];auto r=std::to_chars(b,b+sizeof(b),value,std::chars_format::general,17);return r.ec==std::errc{}&&fwrite(b,1,r.ptr-b,out)==size_t(r.ptr-b)&&fputc(sep,out)!=EOF;};if(p.metadata.method)ok=fprintf(out,"GTM1 %u %u %u ",p.metadata.method,p.metadata.instrument,p.metadata.pickup)>0&&number(p.metadata.rate,' ')&&number(p.metadata.noise);if(ok&&positions){bool rich=std::any_of(positions->begin(),positions->end(),[](const auto& slot){return slot.observations!=1||has_missing(slot);});ok=fputs(rich?"GTP4 36\n":"GTP3 36\n",out)>=0;for(unsigned i=0;i<36&&ok;++i){const auto& slot=(*positions)[i];ok=fprintf(out,"NOTE %u %d ",i+1,guided_midi(i))>0&&number(slot.volume,' ')&&number(slot.mag.size(),rich?' ':'\n');if(ok&&rich)ok=number(slot.observations);for(size_t k=0;k<slot.mag.size()&&ok;++k){ok=number(slot.mag[k],rich?' ':'\n');if(ok&&rich)ok=number(slot.hits[k],' ')&&number(slot.m2[k]);}}}else if(ok){ok=fputs(p.observations?"GTP2 ":"GTP1 ",out)>=0;if(ok)ok=number(p.start,' ')&&number(p.step,' ')&&number(p.volume,p.observations?' ':'\n');if(ok&&p.observations)ok=number(p.observations);for(size_t i=0;i<p.mag.size()&&ok;++i){ok=number(p.mag[i],p.observations?' ':'\n');if(ok&&p.observations)ok=number(p.hits[i],' ')&&number(p.m2[i]);}}if(fflush(out))ok=false;if(fsync(fd))ok=false;if(fclose(out))ok=false;if(final.empty())final=file.substr(0,file.size()-4);if(ok&&link(file.c_str(),final.c_str())!=0)ok=false;unlink(file.c_str());if(!ok)throw std::runtime_error("cannot publish capture");return final;
}
}
std::string save_capture(const Profile& p,bool target,const std::string& name,unsigned pickup,const GuidedProfiles* positions,unsigned instrument){
 validate_capture_output(p,name,pickup,positions,instrument);
 constexpr const char* pickups[]={"","Neck","Middle","Bridge","Neck+Middle","Middle+Bridge"};
 std::string prefix=target?"Target":"Source";if(!name.empty())prefix+=" - "+name;if(pickup)prefix+=" - "+std::string(pickups[pickup]);if(instrument)prefix+=" - "+std::string(instruments[instrument].label);prefix+="-XXXXXX.gtprofile.tmp";
 namespace fs=std::filesystem;const char* custom=std::getenv("RESOMATCHA_CAPTURE_DIR");const char* xdg=std::getenv("XDG_DATA_HOME");const char* home=std::getenv("HOME");fs::path dir;if(custom&&*custom)dir=custom;else if(xdg&&*xdg)dir=fs::path(xdg)/"resomatcha/captures";else if(home&&*home)dir=fs::path(home)/".local/share/resomatcha/captures";else throw std::runtime_error("no capture directory");if(!dir.is_absolute())throw std::runtime_error("capture directory must be absolute");fs::create_directories(dir);std::string file=(dir/prefix).string();if(file.size()>=1024)throw std::runtime_error("capture path too long");return publish_capture(p,positions,file,{},14);
}
std::string save_capture_file(const Profile& p,const std::string& output,const GuidedProfiles* positions){
 validate_capture_output(p,{},p.metadata.pickup,positions,p.metadata.instrument);
 if(output.empty())throw std::runtime_error("empty output path");
 std::filesystem::path dest(output);
 if(dest.filename().empty())throw std::runtime_error("invalid output filename");
 auto parent=dest.parent_path();
 if(parent.empty())parent=".";
 return publish_capture(p,positions,(parent/".resomatcha-cap-XXXXXX.tmp").string(),output,4);
}
}
