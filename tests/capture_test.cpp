#include "capture.hpp"
#include <cassert>
#include <cmath>
#include <iostream>
#include <vector>
#include <algorithm>
constexpr double pi=3.14159265358979323846;
std::vector<float> signal(unsigned rate,unsigned n=12,bool target=false){std::vector<float>x(rate*(n*2+1));for(unsigned i=0;i<n;++i){int open[]={40,45,50,55,59,64};double f=n==36?440*std::pow(2.,(open[i/6]+int(i%6)-69)/12.):82.406889*std::pow(2.,i/12.);for(unsigned j=0;j<rate;++j){double t=double(j)/rate,y=0;for(unsigned k=1;k<=19;++k){double g=target?1/std::sqrt(1+std::pow(f*k/1700,4)):1.;y+=g*std::sin(2*pi*f*k*t)/std::pow(k,1.3);}x[i*2*rate+rate/2+j]=.15*y*std::exp(-3*t)*std::min(t/.005,1.);}}return x;}
void guided_native(){for(unsigned rate:{44100u,48000u}){std::array<resomatcha::CaptureResult,36> notes;auto full=signal(rate,36);for(unsigned i=0;i<36;++i){std::vector<float> one(rate*3);std::copy_n(full.begin()+i*2*rate,2*rate,one.begin());notes[i]=resomatcha::capture_note(one.data(),one.size(),rate,resomatcha::guided_midi(i));if(notes[i].error)std::cerr<<"guided native "<<rate<<" index="<<i<<" error="<<notes[i].error<<"\n";assert(notes[i].error==resomatcha::CaptureOK&&notes[i].midi==resomatcha::guided_midi(i));}auto r=resomatcha::combine_notes(notes);assert(r.error==resomatcha::CaptureOK&&r.notes==36&&r.unique==30&&r.quality==100);assert(r.profile.mag.size()>10000);for(auto v:r.profile.mag)assert(std::isfinite(v)&&v>0);if(rate==44100)assert(r.profile.start+r.profile.mag.size()-1<=20000);notes[0].error=resomatcha::CapturePitch;assert(resomatcha::combine_notes(notes).error!=resomatcha::CaptureOK);std::cout<<"guided native "<<rate<<" 36/36 PASS\n";}}
void reference_native(){
 auto x=signal(48000,36);auto r=resomatcha::capture_reference(x.data(),x.size(),48000);
 std::cout<<"reference native: notes="<<r.notes<<" unique="<<r.unique<<" error="<<r.error<<" bins="<<r.profile.mag.size()<<std::endl;
 assert(r.error==resomatcha::CaptureOK&&r.notes==36&&r.unique==30&&r.profile.mag.size()==23916&&!r.profile.observations);
 auto y=x;for(auto& v:y)v*=.5f;auto t=resomatcha::capture_reference(y.data(),y.size(),48000);assert(t.error==resomatcha::CaptureOK&&t.profile.mag==r.profile.mag&&t.profile.volume==r.profile.volume*.5);
 assert(resomatcha::capture_reference(x.data(),x.size(),44100).error==resomatcha::CaptureInternal);
 x[0]=1;assert(resomatcha::capture_reference(x.data(),x.size(),48000).error==resomatcha::CaptureClipped);
 std::fill(x.begin(),x.end(),0);assert(resomatcha::capture_reference(x.data(),x.size(),48000).error==resomatcha::CaptureTooShort);
 auto few=signal(48000,3);assert(resomatcha::capture_reference(few.data(),few.size(),48000).error==resomatcha::CaptureNotes);
 std::cout<<"reference normalization, 48k restriction, clipping, silence, short capture PASS\n";
}
int main(){reference_native();
 {auto noisy=signal(48000);for(size_t i=0;i<noisy.size();++i)noisy[i]+=(i%2?.001f:-.001f);auto r=resomatcha::capture(noisy.data(),noisy.size(),48000);assert(r.error==resomatcha::CaptureOK);assert(std::abs(r.noiseDb+60)<.001&&r.snrDb>20&&r.snrDb<60);std::cout<<"noise diagnostic: "<<r.noiseDb<<" dBFS, attack/noise "<<r.snrDb<<" dB\n";}
 guided_native();for(unsigned rate:{48000u,44100u}){auto x=signal(rate);auto r=resomatcha::capture(x.data(),x.size(),rate);std::cout<<rate<<": notes="<<r.notes<<" unique="<<r.unique<<" error="<<r.error<<" bins="<<r.profile.mag.size()<<std::endl;assert(r.error==resomatcha::CaptureOK&&r.notes==12&&r.unique==12);assert(r.profile.mag.size()>10000);assert(r.profile.volume>0);for(auto v:r.profile.mag)assert(std::isfinite(v)&&v>0);if(rate==44100)assert(r.profile.start+r.profile.mag.size()-1<=20000);x[0]=1;assert(resomatcha::capture(x.data(),x.size(),rate).error==resomatcha::CaptureClipped);std::fill(x.begin(),x.end(),0);assert(resomatcha::capture(x.data(),x.size(),rate).error==resomatcha::CaptureTooShort);}auto full=signal(48000,36);auto all=resomatcha::capture(full.data(),full.size(),48000);std::cout<<"36 notes: valid="<<all.notes<<" unique="<<all.unique<<" quality="<<all.quality<<std::endl;assert(all.error==resomatcha::CaptureOK&&all.notes==36&&all.unique==30&&all.quality==100);auto x=signal(48000,3);auto r=resomatcha::capture(x.data(),x.size(),48000);assert(r.error==resomatcha::CaptureNotes);std::cout<<"native capture PASS\n";}
