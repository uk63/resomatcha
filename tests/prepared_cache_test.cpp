// Inspect worker-owned slots without exposing a test API on the LV2 descriptor.
#include <chrono>
// Exclusive elapsed times. Nested file reads are excluded from digest time.
namespace probe {
using Clock=std::chrono::steady_clock;
struct Totals { double read=0,hash=0,parse=0,cache=0,ir=0; };
inline Totals totals;
struct Scope {
 static inline Scope* current=nullptr;
 Scope* parent=current;
 double& value;
 double nested=0;
 Clock::time_point start=Clock::now();
 explicit Scope(double& v):value(v){current=this;}
 ~Scope(){
  double elapsed=std::chrono::duration<double,std::micro>(Clock::now()-start).count();
  value+=elapsed-nested;
  if(parent)parent->nested+=elapsed;
  current=parent;
 }
};
}
#define RESOMATCHA_WORKER_SCOPE(stage) probe::Scope timer_##stage(probe::totals.stage)
#include "plugin.cpp"
#include "capture.hpp"
#include <cassert>
#include <filesystem>
#include <fstream>
#include <iostream>
#include <memory>

int main(){
 const char* parent=std::getenv("RESOMATCHA_WORKER_DIR");
 std::string pattern=std::string(parent?parent:"/tmp")+"/resomatcha-prepared-XXXXXX";
 char* dir=pattern.data();
 assert(mkdtemp(dir));
 const std::string base=std::string(dir)+"/";
 auto file=[&](int i){return base+std::to_string(i)+".gtprofile";};
 auto write=[&](int i,int magnitude){
  std::ofstream out(file(i));
  out<<"GTP1 83 1 0.1\n";
  for(int k=83;k<=24000;++k) out<<magnitude<<'\n';
  assert(out);
 };
 for(int i=0;i<=5;++i) write(i,i==0?1:2);
 LV2_URID_Map map{nullptr,[](void*,const char*)->uint32_t{return 1;}};
 auto instance=std::make_unique<Plugin>(48000,&map,nullptr);
 auto& p=*instance;
 auto path=[&](int i){Path v{};auto str=file(i);assert(str.size()<v.size());std::copy(str.begin(),str.end(),v.begin());return v;};
 p.submitted.source=path(0);
 auto select=[&](int i){p.submitted.target=path(i);p.compute();assert(p.resultOk);};
 select(1);
 const auto bank=*p.result;
 const auto curve=p.resultCurve;
 const auto digest=p.resultTargetHash;
 for(int i=2;i<=4;++i) select(i);
 assert(p.targetCache.loads()==4);
 select(1);
 assert(p.targetCache.loads()==4 && p.resultTargetHash==digest);
 assert(p.result->head==bank.head && p.result->parts==bank.parts && p.resultCurve==curve);
 select(5);select(1);assert(p.targetCache.loads()==5);
 select(2);assert(p.targetCache.loads()==6); // least recently used
 p.submitted.target=path(1);
 p.submitted.morph=1;p.submitted.morphWeight=0;
 select(1);assert(p.result->n==1);
 p.submitted.morph=0;p.submitted.morphWeight=100;
 select(2);
 write(1,3);select(1);assert(p.resultTargetHash!=digest && p.resultCurve!=curve);
 p.submitted.targetPin=digest;p.compute();assert(!p.resultOk);
 // The path and size are unchanged. Reject a rewrite after restore, then
 // accept the saved bytes again, including repeated prepared-bank hits.
 for(int i=0;i<5;++i){
  write(1,2);select(1);assert(p.resultTargetHash==digest && p.resultCurve==curve);
  write(1,3);p.compute();assert(!p.resultOk);
 }
 write(1,2);select(1);
 p.submitted.targetPin={};
 select(2);std::filesystem::remove(file(1));p.submitted.target=path(1);
 p.compute();assert(!p.resultOk);
 select(2);auto sh=p.resultSourceHash;
 write(0,2);select(2);assert(p.resultSourceHash!=sh);
 std::ofstream(file(0))<<"invalid";p.compute();assert(!p.resultOk);

 // Phase 5.8.4 (4.3): pin mismatch on BOTH Source and Target must invalidate both
 // ProfileCache and prepared banks so subsequent unpinned requests never reuse stale IR/digest.
 {
  write(0,1);write(1,2);
  p.submitted={};
  p.submitted.source=path(0);p.submitted.target=path(1);
  p.compute();assert(p.resultOk);
  auto srcHashV1=p.resultSourceHash, tgtHashV1=p.resultTargetHash;
  auto curveV1=p.resultCurve;
  // Normal unpinned warm hit performs ZERO extra profile_digest hash.
  probe::totals={};
  p.compute();assert(p.resultOk && probe::totals.hash==0);

  // Overwrite Target in-place (same byte size), fail pinned request, then unpinned request MUST reload fresh Target!
  write(1,4);
  auto tgtHashV2=resomatcha::profile_digest(file(1).c_str());
  assert(tgtHashV2!=tgtHashV1);
  p.submitted.targetPin=tgtHashV1;
  p.compute();assert(!p.resultOk);
  p.submitted.targetPin={};
  p.compute();assert(p.resultOk && p.resultTargetHash==tgtHashV2 && p.resultCurve!=curveV1);
  auto curveV2=p.resultCurve;

  // Populate pinned prepared bank, overwrite Source in-place (same byte size), fail pinned recall,
  // then unpinned request MUST reload fresh Source!
  p.submitted.sourcePin=srcHashV1;p.submitted.targetPin=tgtHashV2;
  p.compute();assert(p.resultOk);
  write(0,3);
  auto srcHashV2=resomatcha::profile_digest(file(0).c_str());
  assert(srcHashV2!=srcHashV1);
  p.compute();assert(!p.resultOk);
  p.submitted.sourcePin={};p.submitted.targetPin={};
  p.compute();assert(p.resultOk && p.resultSourceHash==srcHashV2 && p.resultCurve!=curveV2);
 }

 if(std::getenv("RESOMATCHA_WORKER_TIMING")){
  assert(setenv("RESOMATCHA_CAPTURE_DIR",dir,1)==0);
  resomatcha::GuidedProfiles slots;
  for(unsigned i=0;i<slots.size();++i){
   auto& s=slots[i];s.volume=.1;s.mag.assign(23918,1.+i*.01);
   s.observations=1;s.hits.assign(23918,1);s.m2.assign(23918,0);
  }
  auto save=[&](const char* label){
   auto aggregate=resomatcha::aggregate_guided(slots);
   return resomatcha::save_capture(aggregate,false,label,0,&slots);
  };
  auto source=save("Source"),a=save("A");
  slots[0].mag.assign(23918,1.25);
  auto b=save("B");
  auto assign=[](Path& path,const std::string& name){
   path={};assert(name.size()<path.size());std::copy(name.begin(),name.end(),path.begin());
  };
  p.submitted={};assign(p.submitted.source,source);
  p.submitted.sourcePin=resomatcha::profile_digest(source.c_str());
  auto pinA=resomatcha::profile_digest(a.c_str()),pinB=resomatcha::profile_digest(b.c_str());
  std::cout<<"target_bytes,switch,worker_us,source_loads,target_loads,digest_read_us,hash_us,parse_us,ir_us,cache_us\n";
  for(unsigned i=0;i<10;++i){
   auto& target=i%2?b:a;assign(p.submitted.target,target);
   p.submitted.targetPin=i%2?pinB:pinA;
   probe::totals={};
   auto start=std::chrono::steady_clock::now();p.compute();
   double us=std::chrono::duration<double,std::micro>(std::chrono::steady_clock::now()-start).count();
   assert(p.resultOk && p.resultTargetHash==p.submitted.targetPin);
   const auto& times=probe::totals;
   if(i>=2)assert(times.parse==0 && times.ir==0 && times.hash>0);
   std::cout<<std::filesystem::file_size(target)<<','<<i<<','<<us<<','<<p.sourceCache.loads()<<','<<p.targetCache.loads()
            <<','<<times.read<<','<<times.hash<<','<<times.parse<<','<<times.ir<<','<<times.cache<<'\n';
  }
 }
 std::filesystem::remove_all(dir);
 std::cout<<"prepared cache PASS, slot bytes="<<sizeof(Plugin::Prepared)<<"\n";
}
