#include "capture.hpp"
#include <iostream>
#include <cassert>
#include <algorithm>
#include <filesystem>
#include <fstream>
#include <unistd.h>
#include <random>
#include <cmath>
#include <vector>
constexpr double pi=3.141592653589793;
std::vector<float> make(unsigned rate,unsigned n,double noise,double tone=0,double lead=.5,unsigned harmonics=24,bool gap=false){std::vector<float> x(rate*(n*2+1));std::mt19937 rng(42);std::normal_distribution<double> gaussian(0,noise);for(size_t i=0;i<x.size();++i)x[i]=gaussian(rng)+tone*std::sin(2*pi*2500*i/rate);for(unsigned i=0;i<n;++i){double f=440*std::pow(2.,((n==36?resomatcha::guided_midi(i):40+int(i))-69)/12.);for(unsigned j=0;j<rate;++j){double t=double(j)/rate,y=0;for(unsigned k=1;k<=harmonics;++k)if(!gap||(k!=8&&k!=9))y+=std::sin(2*pi*f*k*t)/std::pow(k,1.3);x[i*2*rate+unsigned(rate*lead)+j]+=.15*y*std::exp(-3*t)*std::min(t/.005,1.);}}return x;}
void report(const resomatcha::CaptureResult& r){std::cout<<"err="<<r.error<<" ns="<<r.noiseStatus<<" notes="<<r.notes<<" midi="<<r.midi<<" band="<<(r.profile.mag.empty()?0:r.profile.mag.size()+82)<<" snr="<<r.snrDb<<'\n';}
int main(){
 for(auto rate:{48000u,44100u}){
  auto x=make(rate,1,.001,.001);auto old=resomatcha::capture_note(x.data(),x.size(),rate,40),aware=resomatcha::capture_note(x.data(),x.size(),rate,40,18);
  std::cout<<rate<<" legacy ";report(old);std::cout<<"aware ";report(aware);
  assert(old.error==0&&old.noiseStatus==0&&old.profile.mag.size()>10000);
  assert(aware.error==0&&aware.noiseStatus==1&&aware.profile.mag.size()+82>=1900&&aware.profile.mag.size()+82<=2050);
  auto g=make(rate,1,.001,.001,.5,24,true);auto missing=resomatcha::capture_note(g.data(),g.size(),rate,40,18);report(missing);assert(missing.error==0&&resomatcha::has_missing(missing.profile));assert(missing.profile.hits[700-83]==0&&missing.profile.mag[700-83]==0&&missing.profile.m2[700-83]==0);assert(missing.profile.hits[1100-83]==1);std::cout<<"missing harmonics: 700 Hz absent, 1100 Hz valid\n";
  auto scaled=x;for(float& v:scaled)v*=.5f;auto half=resomatcha::capture_note(scaled.data(),scaled.size(),rate,40,18);assert(half.error==0&&half.profile.mag==aware.profile.mag&&half.profile.volume==aware.profile.volume*.5);
  auto noisy=make(rate,1,.01,.001);auto permissive=resomatcha::capture_note(noisy.data(),noisy.size(),rate,40,18),strict=resomatcha::capture_note(noisy.data(),noisy.size(),rate,40,36);std::cout<<"noisy permissive ";report(permissive);std::cout<<"strict ";report(strict);
  assert(permissive.error==0&&permissive.profile.mag.size()<aware.profile.mag.size());assert(strict.error==resomatcha::CaptureNotes&&strict.noiseStatus==3&&strict.profile.mag.empty());
  auto early=make(rate,1,.001,0,0);auto rejected=resomatcha::capture_note(early.data(),early.size(),rate,40,18);assert(rejected.error==resomatcha::CaptureNotes&&rejected.noiseStatus==2);
  assert(resomatcha::capture_note(x.data(),x.size(),rate,40,-18).error!=0);
  auto full=make(rate,36,.0002,.001);resomatcha::GuidedProfiles slots;std::array<resomatcha::CaptureResult,36> notes;
  for(unsigned i=0;i<36;++i){std::vector<float> one(rate*3);std::copy_n(full.begin()+i*2*rate,2*rate,one.begin());notes[i]=resomatcha::capture_note(one.data(),one.size(),rate,resomatcha::guided_midi(i),18);if(notes[i].error)report(notes[i]);assert(notes[i].error==0);slots[i]=notes[i].profile;}
  auto combined=resomatcha::combine_notes(notes);assert(combined.error==0&&combined.notes==36&&combined.unique==30);
  char dir[]="/tmp/resomatcha-noise-test-XXXXXX";assert(mkdtemp(dir));setenv("RESOMATCHA_CAPTURE_DIR",dir,1);auto path=resomatcha::save_capture(combined.profile,false,"Noise",0,&slots);auto read=resomatcha::load_guided(path);for(unsigned i=0;i<36;++i)assert(read[i].mag==slots[i].mag&&read[i].hits==slots[i].hits);auto agg=resomatcha::load(path);assert(agg.mag==combined.profile.mag&&agg.hits==combined.profile.hits);auto ir=resomatcha::generate(agg,agg,rate,false,12,false,1,false,true);assert(ir.h[0]==1.f);bool rejectedRef=false;try{resomatcha::generate(slots[0],slots[0],48000,true,12,false);}catch(...){rejectedRef=true;}assert(rejectedRef);
  resomatcha::accumulate(slots[0],read[0]);auto merged=resomatcha::aggregate_guided(slots);auto rich=resomatcha::save_capture(merged,false,"Noise merged",0,&slots);assert(resomatcha::load_guided(rich)[0].observations==2);std::filesystem::remove_all(dir);std::cout<<rate<<" guided 36/36, GTP3/GTP4 short-band roundtrip PASS\n";
 }
 auto x=make(48000,12,.001,.001);auto r=resomatcha::capture(x.data(),x.size(),48000,18);report(r);assert(r.error==0&&r.notes==12&&r.profile.observations==12&&r.profile.mag.size()<5000);
 std::cout<<"noise-aware capture PASS\n";
}
