#include "core.hpp"
#include "capture.hpp"
#include "profile_cache.hpp"
#include <cassert>
#include <cmath>
#include <iostream>
#include <filesystem>
#include <unistd.h>
int main(){
 resomatcha::GuidedProfiles slots;for(auto& p:slots){p.volume=.1;p.mag.assign(12000,1);p.observations=1;p.hits.assign(12000,1);p.m2.assign(12000,0);}
 auto q=resomatcha::diagnose_guided(slots);assert(q.recommended==1&&q.positions[0].relativeSpread==-1&&q.positions[0].repeatCoverage==0);
 auto base=slots[0];for(auto& p:slots)resomatcha::accumulate(p,base);q=resomatcha::diagnose_guided(slots);assert(q.recommended==0&&q.positions[0].relativeSpread==0&&q.positions[0].repeatCoverage==1);
 auto loud=base;loud.volume=.2;loud.mag.assign(12000,3);resomatcha::accumulate(slots[13],loud);q=resomatcha::diagnose_guided(slots);assert(q.recommended==14&&q.positions[13].observations==3&&q.positions[13].relativeSpread>.25);
 auto a=resomatcha::aggregate_guided(slots),b=resomatcha::aggregate_balanced(slots);assert(a.observations==73&&b.observations==36);assert(std::abs(a.mag[100]-75./73)<1e-12);assert(std::abs(b.mag[100]-(35.+5./3)/36)<1e-12);
 auto before=b;auto repeat=slots[13];resomatcha::accumulate(slots[13],repeat);b=resomatcha::aggregate_balanced(slots);assert(before.mag==b.mag&&before.volume==b.volume&&before.m2==b.m2);
 slots[0]=base;auto shortTake=base;shortTake.mag.resize(9918);shortTake.hits.resize(9918);shortTake.m2.resize(9918);resomatcha::accumulate(slots[0],shortTake);assert(slots[0].hits.back()==1);
 char temp[]="/tmp/resomatcha-quality-XXXXXX";assert(mkdtemp(temp));setenv("RESOMATCHA_CAPTURE_DIR",temp,1);auto f=resomatcha::save_capture(resomatcha::aggregate_guided(slots),false,"quality",0,&slots);resomatcha::ProfileCache cache;assert(cache.get(f).mag==resomatcha::aggregate_guided(slots).mag);assert(cache.get(f,true).mag==resomatcha::aggregate_balanced(slots).mag);assert(cache.loads()==1&&cache.quality().recommended==14);std::filesystem::remove_all(temp);
 std::cout<<"quality: unknown vs measured repeatability, unstable slot 14, equal weighting invariant, cache mode reuse PASS\n";
}
