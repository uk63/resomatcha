#include "capture.hpp"
#include <cassert>
#include <cmath>
#include <iostream>
#include <filesystem>
#include <unistd.h>
#include <complex>
#include <vector>
constexpr double pi=3.141592653589793;
static std::vector<float> signal(unsigned rate,int midi){std::vector<float> x(rate*3);double f=440*std::pow(2.,(midi-69)/12.);for(unsigned j=0;j<rate;++j){double t=double(j)/rate,y=0;for(unsigned k=1;k<=32;++k)y+=std::sin(2*pi*f*k*t)/std::pow(k,1.3);x[rate/2+j]=.15*y*std::exp(-3*t)*std::min(t/.005,1.);}return x;}
static double response(const resomatcha::IR& ir,double f,unsigned rate){std::complex<double> v{};for(size_t i=0;i<ir.h.size();++i)v+=double(ir.h[i])*std::polar(1.,-2*pi*f*i/rate);return 20*std::log10(std::abs(v));}
int main(){char dir[]="/tmp/resomatcha-instrument-test-XXXXXX";assert(mkdtemp(dir));setenv("RESOMATCHA_CAPTURE_DIR",dir,1);
 static_assert(resomatcha::instruments[10].count()==36);
 static_assert(resomatcha::instruments[11].count()==36 && resomatcha::instruments[11].bass());
 for(unsigned i=0;i<36;i++)assert(resomatcha::instruments[11].midi(i)==resomatcha::instruments[9].midi(i)-1);
 for(unsigned i=0;i<36;i++)assert(resomatcha::instruments[10].midi(i)==resomatcha::instruments[2].midi(i)-1);
 for(unsigned rate:{44100u,48000u})for(unsigned mode=1;mode<resomatcha::instruments.size();++mode){const auto& spec=resomatcha::instruments[mode];std::vector<resomatcha::CaptureResult> notes(spec.count());unsigned count=spec.count();
  for(unsigned i=0;i<count;++i){auto x=signal(rate,spec.midi(i));notes[i]=resomatcha::capture_note(x.data(),x.size(),rate,spec.midi(i),18,mode);auto& r=notes[i];if(r.error)std::cerr<<rate<<" mode="<<mode<<" slot="<<i<<" expected="<<spec.midi(i)<<" got="<<r.midi<<" err="<<r.error<<'\n';assert(r.error==0&&r.midi==spec.midi(i)&&r.profile.start==spec.start);}
  std::cout<<rate<<" "<<spec.label<<" "<<count<<" notes PASS, low midi="<<spec.midi(0)<<"\n";
  auto wrong=signal(rate,spec.midi(0)+2);assert(resomatcha::capture_note(wrong.data(),wrong.size(),rate,spec.midi(0),18,mode).error==resomatcha::CapturePitch);
  {auto agg=resomatcha::combine_instrument_notes(notes.data(),notes.size(),mode);assert(agg.error==0&&agg.notes==spec.count()&&agg.unique==spec.unique()&&agg.quality==100);auto path=resomatcha::save_capture(agg.profile,false,"Test",0,nullptr,mode);assert(path.find(spec.label)!=std::string::npos);auto read=resomatcha::load(path);assert(read.mag==agg.profile.mag&&read.hits==agg.profile.hits&&read.start==spec.start);assert(resomatcha::generate(read,read,rate,false,12,false).h[0]==1.f);bool rejected=false;try{resomatcha::generate(read,read,48000,true,12,false);}catch(...){rejected=true;}assert(rejected);}
 }
 for(unsigned rate:{44100u,48000u}){resomatcha::Profile s{1.,resomatcha::Vec(1001-25,1.),25,1},t=s;for(auto& v:t.mag)v*=2;for(bool reg:{false,true}){auto ir=resomatcha::generate(s,t,rate,false,12,false,1,false,reg);resomatcha::apply_gain_safety(ir,resomatcha::GainSafety::Reject);double low=response(ir,10,rate),bass=response(ir,55,rate);std::cout<<rate<<" reg="<<reg<<" 10Hz="<<low<<" 55Hz="<<bass<<"\n";assert(std::abs(low)<1&&bass>5.5&&bass<6.5);}}
 for(unsigned rate:{44100u,48000u})for(unsigned mode=1;mode<resomatcha::instruments.size();++mode){const auto& spec=resomatcha::instruments[mode];resomatcha::Profile s{1.,resomatcha::Vec(1001-spec.start,1.),double(spec.start),1},t=s;for(auto& v:t.mag)v*=2;for(bool reg:{false,true}){auto ir=resomatcha::generate(s,t,rate,false,12,false,1,false,reg);double f=440*std::pow(2.,(spec.midi(0)-69)/12.);double db=response(ir,f,rate);std::cout<<rate<<" mode="<<mode<<" reg="<<reg<<" lowest="<<f<<" Hz dB="<<db<<"\n";assert(std::abs(db-6.0206)<1.2);}}
 std::filesystem::remove_all(dir);
}
