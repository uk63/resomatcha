#include "core.hpp"
#include "capture.hpp"
#include <cassert>
#include <cmath>
#include <iostream>
#include <filesystem>
#include <fstream>
#include <unistd.h>
int main(){
 resomatcha::Profile a{.1,{1,2,3,4},83,1,1,{1,1,1,1},{0,0,0,0}};
 resomatcha::Profile b{.3,{3,4,5,6,7},83,1,1,{1,1,1,1,1},{0,0,0,0,0}};
 auto c=a;resomatcha::accumulate(c,b);assert(c.observations==2&&std::abs(c.volume-.2)<1e-15&&c.mag==resomatcha::Vec({2,3,4,5,7})&&c.hits==std::vector<unsigned>({2,2,2,2,1})&&c.m2==resomatcha::Vec({2,2,2,2,0}));
 auto d=c;resomatcha::accumulate(d,c);assert(d.observations==4&&d.mag==c.mag&&d.m2[0]==4);assert(resomatcha::confidence(d,83)>resomatcha::confidence(c,83)&&resomatcha::confidence(c,87)<resomatcha::confidence(c,83)&&resomatcha::confidence(c,88)==0);
 char tmp[]="/tmp/resomatcha-stats-XXXXXX";assert(mkdtemp(tmp));setenv("RESOMATCHA_CAPTURE_DIR",tmp,1);auto f=resomatcha::save_capture(c,false);auto e=resomatcha::load(f);assert(e.mag==c.mag&&e.m2==c.m2&&e.hits==c.hits&&e.volume==c.volume&&e.observations==c.observations);
 auto invalid=c;invalid.hits[0]=0;try{resomatcha::validate_statistics(invalid);assert(false);}catch(const std::runtime_error&){}
 resomatcha::Profile legacy=c;legacy.observations=0;legacy.hits.clear();legacy.m2.clear();try{resomatcha::accumulate(c,legacy);assert(false);}catch(const std::runtime_error&){}
 resomatcha::Profile flat{1,resomatcha::Vec(23918,1),83,1}, boosted{1,resomatcha::Vec(23918,4),83,1,4,std::vector<unsigned>(23918,1),resomatcha::Vec(23918,0)};
 auto plain=resomatcha::generate(flat,boosted,48000,false,24,false);auto aware=resomatcha::generate(flat,boosted,48000,false,24,false,1,true);assert(std::abs(aware.h[0]-1)<std::abs(plain.h[0]-1));assert(resomatcha::generate(flat,boosted,48000,true,24,false).h==resomatcha::generate(flat,boosted,48000,true,24,false,1,true).h);
 std::filesystem::remove_all(tmp);std::cout<<"pooled mean/M2/counts, partial coverage, confidence, GTP2 roundtrip, invalid stats, legacy rejection and Reference unchanged PASS\n";
}
