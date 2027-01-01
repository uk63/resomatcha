#include "core.hpp"
#include "capture.hpp"
#include "profile_cache.hpp"
#include <cassert>
#include <cmath>
#include <complex>
#include <filesystem>
#include <iostream>
#include <fstream>
#include <unistd.h>
static double response(const resomatcha::IR& ir,double f,double rate){std::complex<double> z{};for(size_t i=0;i<ir.h.size();++i)z+=double(ir.h[i])*std::polar(1.,-2*3.141592653589793*f*i/rate);return 20*std::log10(std::max(1e-12,std::abs(z)));}
int main(){
 resomatcha::Profile source{.1,resomatcha::Vec(23918,1),83,1,1,std::vector<unsigned>(23918,1),resomatcha::Vec(23918,0)};
 auto target=source;for(auto& x:target.mag)x=2;for(size_t k=2500-83;k<=3500-83;++k){target.mag[k]=0;target.hits[k]=0;}resomatcha::validate_statistics(target);
 assert(resomatcha::has_missing(target)&&resomatcha::confidence(target,3000)==0);auto missing=target;resomatcha::accumulate(missing,target);assert(missing.hits[3000-83]==0&&missing.mag[3000-83]==0&&missing.m2[3000-83]==0);resomatcha::accumulate(missing,source);assert(missing.hits[3000-83]==1&&missing.mag[3000-83]==1&&missing.m2[3000-83]==0);
 for(auto rate:{44100.,48000.})for(bool reg:{false,true}){auto ir=resomatcha::generate(source,target,rate,false,12,false,1,false,reg);double valid=response(ir,1000,rate),gap=response(ir,3000,rate);std::cout<<rate<<" regularized="<<reg<<" 1kHz="<<valid<<" dB 3kHz="<<gap<<" dB taps="<<ir.h.size()<<'\n';assert(valid>5.5&&valid<6.5&&std::abs(gap)<.1);auto half=resomatcha::generate(source,target,rate,false,12,false,.5,false,reg);assert(std::abs(response(half,3000,rate))<.1&&std::abs(response(half,1000,rate)-valid*.5)<.1);}
 bool rejected=false;try{resomatcha::generate(source,target,48000,true,12,false);}catch(...){rejected=true;}assert(rejected);
 char dir[]="/tmp/resomatcha-missing-XXXXXX";assert(mkdtemp(dir));setenv("RESOMATCHA_CAPTURE_DIR",dir,1);auto file=resomatcha::save_capture(target,false,"mask");auto loaded=resomatcha::load(file);assert(loaded.mag==target.mag&&loaded.hits==target.hits&&loaded.m2==target.m2);
 resomatcha::GuidedProfiles slots;for(auto& p:slots)p=target;slots[0]=source;auto a=resomatcha::aggregate_guided(slots),b=resomatcha::aggregate_balanced(slots);assert(a.hits[3000-83]==1&&a.mag[3000-83]==1&&b.hits[3000-83]==1&&b.mag[3000-83]==1);auto f=resomatcha::save_capture(a,true,"mask",0,&slots);std::ifstream in(f);std::string tag;in>>tag;assert(tag=="GTP4");auto read=resomatcha::load_guided(f);assert(read[1].hits==target.hits&&read[1].mag==target.mag);resomatcha::ProfileCache cache;assert(cache.get(f).hits==a.hits&&cache.get(f,true).hits==b.hits);
 for(auto& p:slots){p.mag.resize(918);p.hits.resize(918);p.m2.resize(918);}auto quality=resomatcha::diagnose_guided(slots);assert(quality.positions[0].measuredCoverage>0&&quality.positions[0].measuredCoverage<.12);auto shortFile=resomatcha::save_capture(resomatcha::aggregate_guided(slots),true,"short",0,&slots);assert(cache.get(shortFile).mag.size()==918);
 for(int which=0;which<2;++which){auto bad=target;if(which==0)bad.mag[3000-83]=1;else bad.m2[3000-83]=1;bool invalid=false;try{resomatcha::validate_statistics(bad);}catch(...){invalid=true;}assert(invalid);}
 std::filesystem::remove_all(dir);std::cout<<"missing-bin statistics, both DSP modes, Morph, serialization, balanced cache, short-band diagnostic and invalid placeholder PASS\n";
}
