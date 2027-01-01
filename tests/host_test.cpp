#include "lv2_api.hpp"
#include "core.hpp"
#include "audio_guard.hpp"
#include <limits>
#include <chrono>
#include "capture.hpp"
#include <unistd.h>
#include "response.hpp"
#include <dlfcn.h>
#include <map>
#include <string>
#include <vector>
#include <array>
#include <cstring>
#include <cassert>
#include <cmath>
#include <fstream>
#include <iostream>
#include <cstdlib>
#include <filesystem>
struct Host{std::map<std::string,uint32_t> ids;std::map<uint32_t,std::string> state;LV2_Handle instance;const LV2_Worker_Interface* worker;std::vector<char> job,reply;static uint32_t map(void*h,const char*s){auto& m=static_cast<Host*>(h)->ids;auto [i,b]=m.emplace(s,m.size()+1);return i->second;}static LV2_Worker_Status schedule(void*h,uint32_t n,const void*d){auto&v=static_cast<Host*>(h)->job;v.assign((const char*)d,(const char*)d+n);return LV2_WORKER_SUCCESS;}static LV2_Worker_Status respond(void*h,uint32_t n,const void*d){auto&v=static_cast<Host*>(h)->reply;v.assign((const char*)d,(const char*)d+n);return LV2_WORKER_SUCCESS;}void finish(){if(job.empty())return;auto j=std::move(job);job.clear();assert(worker->work(instance,respond,this,j.size(),j.data())==LV2_WORKER_SUCCESS);assert(worker->work_response(instance,reply.size(),reply.data())==LV2_WORKER_SUCCESS);reply.clear();}static LV2_State_Status store(LV2_State_Handle h,uint32_t k,const void*v,size_t n,uint32_t,uint32_t){static_cast<Host*>(h)->state[k]=std::string((const char*)v,n);return LV2_STATE_SUCCESS;}static const void* retrieve(LV2_State_Handle h,uint32_t k,size_t*n,uint32_t*t,uint32_t*f){auto&p=*static_cast<Host*>(h);auto i=p.state.find(k);if(i==p.state.end())return nullptr;*n=i->second.size();*t=map(h,(k==map(h,"urn:resomatcha:sourceSHA256")||k==map(h,"urn:resomatcha:targetSHA256"))?"http://lv2plug.in/ns/ext/atom#String":"http://lv2plug.in/ns/ext/atom#Path");*f=3;return i->second.data();}static char* path(void*,const char*s){return strdup(s);}static void freepath(void*,char*s){free(s);}};
int main(int argc,char**argv){assert(argc==2);void*lib=dlopen(argv[1],RTLD_NOW);if(!lib){std::cerr<<dlerror()<<'\n';return 1;}auto desc=reinterpret_cast<const LV2_Descriptor*(*)(uint32_t)>(dlsym(lib,"lv2_descriptor"))(0);Host host;LV2_URID_Map map{&host,Host::map};LV2_Worker_Schedule schedule{&host,Host::schedule};LV2_State_Map_Path paths{&host,Host::path,Host::path};LV2_State_Free_Path freepath{&host,Host::freepath};LV2_Feature a{"http://lv2plug.in/ns/ext/urid#map",&map},b{"http://lv2plug.in/ns/ext/worker#schedule",&schedule},c{"http://lv2plug.in/ns/ext/state#mapPath",&paths},d{"http://lv2plug.in/ns/ext/state#freePath",&freepath};const LV2_Feature*features[]={&a,&b,&c,&d,nullptr};host.instance=desc->instantiate(desc,48000,".",features);assert(host.instance);host.worker=static_cast<const LV2_Worker_Interface*>(desc->extension_data("http://lv2plug.in/ns/ext/worker#interface"));auto state=static_cast<const LV2_State_Interface*>(desc->extension_data("http://lv2plug.in/ns/ext/state#interface"));std::array<float,64> in{},out{};float controls[]={1,100,0,0,0,12,0,0,0};alignas(8) std::array<unsigned char,4096> control{},notify{};auto id=[&](const char*s){return Host::map(&host,s);};auto put=[](auto& buf,unsigned off,uint32_t v){memcpy(buf.data()+off,&v,4);};auto empty=[&](){control.fill(0);put(control,0,8);put(control,4,id("http://lv2plug.in/ns/ext/atom#Sequence"));};auto send=[&](const char*k,const std::string&v){unsigned off=16;uint32_t len=v.size()+1,pad=(len+7)&~7u,body=48+pad;put(control,0,8+16+body);put(control,off+8,body);put(control,off+12,id("http://lv2plug.in/ns/ext/atom#Object"));put(control,off+20,id("http://lv2plug.in/ns/ext/patch#Set"));put(control,off+24,id("http://lv2plug.in/ns/ext/patch#property"));put(control,off+32,4);put(control,off+36,id("http://lv2plug.in/ns/ext/atom#URID"));put(control,off+40,id(k));put(control,off+48,id("http://lv2plug.in/ns/ext/patch#value"));put(control,off+56,len);put(control,off+60,id("http://lv2plug.in/ns/ext/atom#Path"));memcpy(control.data()+off+64,v.c_str(),len);};
 desc->connect_port(host.instance,0,in.data());desc->connect_port(host.instance,1,out.data());
 desc->connect_port(host.instance,2,control.data());desc->connect_port(host.instance,3,notify.data());
 desc->connect_port(host.instance,4,&controls[0]);desc->connect_port(host.instance,5,&controls[1]);desc->connect_port(host.instance,6,&controls[2]);
 desc->connect_port(host.instance,8,&controls[3]);desc->connect_port(host.instance,9,&controls[4]);desc->connect_port(host.instance,10,&controls[5]);
 desc->connect_port(host.instance,16,&controls[6]);desc->connect_port(host.instance,17,&controls[7]);desc->connect_port(host.instance,18,&controls[8]);
 desc->activate(host.instance);auto run=[&](){put(notify,0,4088);desc->run(host.instance,64);empty();};empty();in.fill(.1);run();assert(std::abs(out[63]-.1)<1e-6);auto s=std::filesystem::absolute("host-source.gtprofile").string(),t=std::filesystem::absolute("host-target.gtprofile").string();for(auto file:{s,t}){std::ofstream o(file);o<<"GTP1 83 1 0.1\n";for(int i=83;i<=24000;i++)o<<(file==s?1:2)<<'\n';}send("urn:resomatcha:sourceProfile","/nonexistent");run();host.finish();run();assert(controls[7]==3);send("urn:resomatcha:sourceProfile",s);run();host.finish();run();for(int i=0;i<20;i++)run();send("urn:resomatcha:targetProfile",t);run();assert(controls[7]==1);assert(state->save(host.instance,Host::store,&host,0,features)!=LV2_STATE_SUCCESS&&host.state.empty());host.finish();run();assert(controls[7]==1);assert(state->save(host.instance,Host::store,&host,0,features)!=LV2_STATE_SUCCESS&&host.state.empty());for(int i=0;i<100;i++)run();assert(controls[7]==2&&controls[8]>=512);assert(std::abs(out[63]-.2)<.002);assert(state->save(host.instance,Host::store,&host,0,features)==LV2_STATE_SUCCESS);assert(host.state.size()==4);
 // State must reject externally modified bytes, and reject restore of a pinned state.
 {std::ifstream f(t,std::ios::binary);std::string original((std::istreambuf_iterator<char>(f)),{});auto saved=host.state;
  {std::ofstream o(t);o<<"GTP1 83 1 0.1\n";for(int i=83;i<=24000;i++)o<<3<<'\n';}
  assert(state->save(host.instance,Host::store,&host,0,features)!=LV2_STATE_SUCCESS&&host.state==saved);
  assert(state->restore(host.instance,Host::retrieve,&host,0,features)!=LV2_STATE_SUCCESS);
  for(int i=0;i<30;i++)run();
  assert(std::abs(out[63]-.2)<.002);
  {std::ofstream o(t,std::ios::binary);o<<original;}assert(state->restore(host.instance,Host::retrieve,&host,0,features)==LV2_STATE_SUCCESS);run();host.finish();for(int i=0;i<30;i++)run();assert(controls[7]==2&&std::abs(out[63]-.2)<.002);
  assert(state->restore(host.instance,Host::retrieve,&host,0,features)==LV2_STATE_SUCCESS);
  {std::ofstream o(t);o<<"GTP1 83 1 0.1\n";for(int i=83;i<=24000;i++)o<<3<<'\n';}
  run();host.finish();for(int i=0;i<30;i++)run();assert(controls[7]==3&&std::abs(out[63]-.2)<.002);
  {std::ofstream o(t,std::ios::binary);o<<original;}assert(state->restore(host.instance,Host::retrieve,&host,0,features)==LV2_STATE_SUCCESS);run();host.finish();for(int i=0;i<30;i++)run();assert(controls[7]==2&&std::abs(out[63]-.2)<.002);
  std::cout<<"external file change: save/restore refused, original content restored PASS\n";
 }
 // Failure mapping the second path must not write the first path.
 {Host fresh;paths.abstract_path=[](void*,const char* path)->char*{return strstr(path,"host-target.gtprofile")?nullptr:strdup(path);};assert(state->save(host.instance,Host::store,&fresh,0,features)!=LV2_STATE_SUCCESS&&fresh.state.empty());paths.abstract_path=Host::path;}
 send("urn:resomatcha:targetProfile","/nonexistent");run();host.finish();for(int i=0;i<30;i++)run();assert(controls[7]==3&&std::abs(out[63]-.2)<.002);auto committed=host.state;assert(state->save(host.instance,Host::store,&host,0,features)!=LV2_STATE_SUCCESS&&host.state==committed);assert(state->restore(host.instance,Host::retrieve,&host,0,features)==LV2_STATE_SUCCESS);run();host.finish();for(int i=0;i<30;i++)run();assert(controls[7]==2);assert(state->save(host.instance,Host::store,&host,0,features)==LV2_STATE_SUCCESS&&host.state==committed);controls[0]=0;for(int i=0;i<100;i++)run();assert(std::abs(out[63]-.1)<.001);controls[0]=1;controls[3]=1;float safety=0,trim=0;desc->connect_port(host.instance,11,&safety);desc->connect_port(host.instance,19,&trim);
 auto high=std::filesystem::absolute("host-high.gtprofile").string();{std::ofstream o(high);o<<"GTP1 83 1 0.1\n";for(int i=83;i<=24000;i++)o<<100<<'\n';}
 in.fill(.001f);send("urn:resomatcha:targetProfile",high);run();host.finish();for(int i=0;i<150;i++)run();assert(controls[7]==3&&trim==0);safety=1;run();host.finish();for(int i=0;i<150;i++)run();assert(controls[7]==2&&trim<0&&std::isfinite(out[63])&&std::abs(out[63])<=.0321);std::cout<<"auto trim PASS, dB="<<trim<<"\n";safety=0;run();host.finish();for(int i=0;i<50;i++)run();assert(controls[7]==3&&trim<0);std::filesystem::remove(high);
 // Exercise morph generation, stale jobs, response to patch:Get, actual impulse and bypass.
 float mode=1,applied=-1;desc->connect_port(host.instance,7,&mode);desc->connect_port(host.instance,20,&applied);
 controls[3]=0;controls[1]=50;controls[0]=1;controls[2]=0;in.fill(0);
 send("urn:resomatcha:targetProfile",t);run();host.finish();for(int i=0;i<100;i++)run();assert(applied==50&&controls[7]==2);
 auto expected=resomatcha::generate(resomatcha::load(s),resomatcha::load(t),48000,false,12,false,.5);
 auto measure=[&](){in.fill(0);for(int i=0;i<150;i++)run();in[0]=1;double err=0;for(unsigned k=0;k<8192;k+=64){run();in.fill(0);for(unsigned j=0;j<64;j++)err=std::max(err,std::abs(double(out[j])-(k+j<expected.h.size()?expected.h[k+j]:0)));}assert(err<2e-5);return err;};
 auto err=measure();
 // A typed patch:Get request, including undersized output buffer and retry.
 auto getPlot=[&](){empty();put(control,0,8+16+32);put(control,24,32);put(control,28,id("http://lv2plug.in/ns/ext/atom#Object"));put(control,36,id("http://lv2plug.in/ns/ext/patch#Get"));put(control,40,id("http://lv2plug.in/ns/ext/patch#property"));put(control,48,4);put(control,52,id("http://lv2plug.in/ns/ext/atom#URID"));put(control,56,id("urn:resomatcha:frequencyResponse"));};
 auto read32=[&](unsigned off){uint32_t v;memcpy(&v,notify.data()+off,4);return v;};
 getPlot();put(notify,0,64);desc->run(host.instance,64);empty();assert(read32(0)<=64);run();
 auto checkPlot=[&](double mix,double g){auto expectedCurve=resomatcha::response::measure(expected.h.data(),expected.h.size(),48000);auto plot=resomatcha::response::plot(expectedCurve,mix,g);bool found=false;for(unsigned off=16;off+16<=8+read32(0);){uint32_t body=read32(off+8);if(body>=48&&read32(off+40)==id("urn:resomatcha:frequencyResponse")){assert(read32(off+60)==id("http://lv2plug.in/ns/ext/atom#Vector"));assert(read32(off+64)==4&&read32(off+68)==id("http://lv2plug.in/ns/ext/atom#Float"));assert(read32(off+56)==8+sizeof(plot));resomatcha::response::Plot got;memcpy(got.data(),notify.data()+off+72,sizeof(got));for(unsigned i=0;i<got.size();i++)assert(std::abs(got[i]-plot[i])<2e-5);found=true;}off+=16+((body+7)&~7u);}assert(found);};
 checkPlot(1,1);
 controls[1]=20;run();controls[1]=75;run();host.finish();run();host.finish();for(int i=0;i<100;i++)run();assert(applied==75);
 controls[1]=0;run();host.finish();for(int i=0;i<100;i++)run();assert(applied==0);expected=resomatcha::generate(resomatcha::load(s),resomatcha::load(t),48000,false,12,false,0);measure();
 mode=0;controls[1]=50;run();host.finish();for(int i=0;i<100;i++)run();assert(applied==-1);expected=resomatcha::generate(resomatcha::load(s),resomatcha::load(t),48000,false,12,false);getPlot();run();checkPlot(.5,1);
 controls[0]=0;getPlot();run();checkPlot(0,1);
 std::cout<<"morph host PASS, max impulse error="<<err<<"; stale requests, vector response, small buffer retry, bypass\n";
 // Equal position weight (Enhanced) vs Reference precedence.
 float balance=0;desc->connect_port(host.instance,15,&balance);
 char dir[]="/tmp/resomatcha-host-quality-XXXXXX";assert(mkdtemp(dir));setenv("RESOMATCHA_CAPTURE_DIR",dir,1);
 resomatcha::GuidedProfiles slots;for(auto& p:slots){p.volume=.1;p.mag.assign(23918,1);p.observations=1;p.hits.assign(23918,1);p.m2.assign(23918,0);}
 auto take=slots[0];for(auto& p:slots)resomatcha::accumulate(p,take);take.mag.assign(23918,4);resomatcha::accumulate(slots[13],take);
 auto profile=resomatcha::aggregate_guided(slots);auto qfile=resomatcha::save_capture(profile,false,"quality",0,&slots);
 auto settle=[&](){for(int i=0;i<100;i++){run();host.finish();}};
 controls[0]=1;controls[1]=100;send("urn:resomatcha:targetProfile","");settle();send("urn:resomatcha:sourceProfile",qfile);settle();
 send("urn:resomatcha:targetProfile",t);settle();expected=resomatcha::generate(profile,resomatcha::load(t),48000,false,12,false);measure();
 balance=1;settle();expected=resomatcha::generate(resomatcha::aggregate_balanced(slots),resomatcha::load(t),48000,false,12,false);auto balancedErr=measure();
 // Reference must ignore balanced aggregation.
 controls[3]=1;settle();expected=resomatcha::generate(profile,resomatcha::load(t),48000,true,12,false);measure();
 send("urn:resomatcha:sourceProfile",s);settle();
 send("urn:resomatcha:targetProfile",qfile);settle();
 send("urn:resomatcha:targetProfile","/nonexistent");settle();assert(controls[7]==3);
 // Regularized matching and floor; Reference takes precedence.
 float reg=1,floorDb=-40;desc->connect_port(host.instance,12,&reg);desc->connect_port(host.instance,13,&floorDb);
 controls[3]=0;balance=0;mode=1;controls[1]=75;send("urn:resomatcha:targetProfile",t);settle();assert(controls[7]==2&&applied==75);
 expected=resomatcha::generate(resomatcha::load(s),resomatcha::load(t),48000,false,12,false,.75,false,true,-40);auto regErr=measure();getPlot();run();checkPlot(1,1);
 floorDb=-20;settle();expected=resomatcha::generate(resomatcha::load(s),resomatcha::load(t),48000,false,12,false,.75,false,true,-20);measure();
 controls[3]=1;settle();expected=resomatcha::generate(resomatcha::load(s),resomatcha::load(t),48000,true,12,false,.75);measure();
 controls[3]=0;reg=0;settle();expected=resomatcha::generate(resomatcha::load(s),resomatcha::load(t),48000,false,12,false,.75);measure();
 std::cout<<"regularized host PASS, max impulse error="<<regErr<<"\n";
 // Reject corrupt audio before convolution history.
 controls[0]=1;controls[1]=100;controls[2]=24;mode=0;settle();
 in.fill(.01f);for(int i=0;i<200;++i)run();const float baseline=out.back();
 assert(std::isfinite(baseline)&&baseline>0);
 for(float bad:{std::numeric_limits<float>::max(),-std::numeric_limits<float>::max(),std::numeric_limits<float>::infinity(),-std::numeric_limits<float>::infinity(),std::numeric_limits<float>::quiet_NaN(),65.f,-65.f}){
  in.fill(.01f);in[17]=bad;run();for(float y:out)assert(std::isfinite(y));
  in.fill(.01f);for(int k=0;k<150;++k){run();for(float y:out)assert(std::isfinite(y));}assert(std::abs(out.back()-baseline)<1e-5);
 }
 controls[2]=std::numeric_limits<float>::quiet_NaN();run();for(float y:out)assert(std::isfinite(y));controls[2]=0;settle();
 desc->connect_port(host.instance,1,in.data());in.fill(.01f);run();for(float y:in)assert(std::isfinite(y));desc->connect_port(host.instance,1,out.data());
 desc->connect_port(host.instance,0,nullptr);run();desc->connect_port(host.instance,0,in.data());desc->connect_port(host.instance,1,nullptr);run();desc->connect_port(host.instance,1,out.data());
 put(notify,0,4088);desc->run(host.instance,0);empty();
#if defined(__SSE2__)
 unsigned csr=_mm_getcsr();_mm_setcsr(csr&~(1u<<15));unsigned before=_mm_getcsr();
#elif defined(__aarch64__)
 uint64_t before;asm volatile("mrs %0, fpcr":"=r"(before));
#endif
 in.fill(std::numeric_limits<float>::denorm_min());run();
#if defined(__SSE2__)
 assert((_mm_getcsr()&~0x3fu)==(before&~0x3fu));_mm_setcsr(csr);
#elif defined(__aarch64__)
 uint64_t after;asm volatile("mrs %0, fpcr":"=r"(after));assert(after==before);
#endif
 for(int k=0;k<150;++k)run();
 for(float y:out)assert(y==0.f);
 auto begin=std::chrono::steady_clock::now();for(int k=0;k<45000;++k){in.fill(k%2?.01f:-.01f);if(k%997==0)in[0]=std::numeric_limits<float>::max();if(k%137==0)controls[0]=1-controls[0];run();for(float y:out)assert(std::isfinite(y));}
 std::cout<<"RT guard PASS: 60s simulated, corrupt samples, finite output, recovery, null/in-place ports, FP control restored; wall seconds="<<std::chrono::duration<double>(std::chrono::steady_clock::now()-begin).count()<<"\n";
 std::filesystem::remove_all(dir);std::cout<<"quality host PASS: balanced impulse error="<<balancedErr<<", reference unchanged\n";
 desc->cleanup(host.instance);dlclose(lib);std::filesystem::remove(s);std::filesystem::remove(t);std::cout<<"mock host PASS: patch:Set, worker, crossfade, state, invalid file retention, bypass\n";}
