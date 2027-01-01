#include "core.hpp"
#include <cassert>
#include <cmath>
#include <complex>
#include <iostream>
#include <algorithm>
#include <stdexcept>
static double db(const resomatcha::IR& h,double f,double fs){std::complex<double> z=0.,w=std::polar(1.,-2*3.141592653589793*f/fs),p=1.;for(auto v:h.h){z+=double(v)*p;p*=w;}return 20*std::log10(std::max(1e-12,std::abs(z)));}
int main(){
 resomatcha::Profile s{.1,resomatcha::Vec(23918,1)},t{.1,resomatcha::Vec(23918,2)};
 for(double fs:{44100.,48000.}){
  auto a=s,b=t;for(size_t i=0;i<a.mag.size();++i){double f=i+83;if(f>=2800&&f<=3200)a.mag[i]=1e-3;if(f>=5800&&f<=6200)b.mag[i]=2e-3;if(f>=12000){a.mag[i]*=1e-4;b.mag[i]*=1e-4;}}
  auto old=resomatcha::generate(a,b,fs,false,12,false),reg=resomatcha::generate(a,b,fs,false,12,false,1,false,true,-40),strong=resomatcha::generate(a,b,fs,false,12,false,1,false,true,-20),weak=resomatcha::generate(a,b,fs,false,12,false,1,false,true,-60);
  std::cout<<fs<<"Hz: healthy="<<db(reg,1000,fs)<<" source null old/new="<<db(old,3000,fs)<<'/'<<db(reg,3000,fs)<<" target null old/new="<<db(old,6000,fs)<<'/'<<db(reg,6000,fs)<<" weak band old/new="<<db(old,15000,fs)<<'/'<<db(reg,15000,fs)<<" taps="<<reg.h.size()<<'\n';
  assert(db(reg,1000,fs)>5.5&&db(reg,1000,fs)<6.2);assert(std::abs(db(reg,3000,fs))<1);assert(std::abs(db(reg,6000,fs))<1);assert(std::abs(db(reg,15000,fs))<.1);assert(std::abs(db(strong,3000,fs))<=std::abs(db(weak,3000,fs))+.1);
  auto half=resomatcha::generate(a,b,fs,false,12,false,.5,false,true,-40);for(double f:{100.,1000.,3000.,6000.,10000.,15000.,fs/2})assert(std::abs(db(half,f,fs)-.5*db(reg,f,fs))<.75);
  auto zero=resomatcha::generate(a,b,fs,false,12,true,0,false,true);assert(zero.h.size()==1&&zero.h[0]==1);
  auto ident=resomatcha::generate(a,a,fs,false,12,false,1,false,true);assert(std::abs(ident.h[0]-1)<1e-6);for(size_t i=1;i<ident.h.size();++i)assert(std::abs(ident.h[i])<1e-6);
  for(auto& v:a.mag)v*=100;for(auto& v:b.mag)v*=100;auto scaled=resomatcha::generate(a,b,fs,false,12,false,1,false,true);for(double f:{100.,1000.,3000.,6000.,10000.,15000.,fs/2})assert(std::abs(db(reg,f,fs)-db(scaled,f,fs))<1e-4);
  b.mag.resize(10000);auto band=resomatcha::generate(a,b,fs,false,12,false,1,false,true);assert(std::abs(db(band,15000,fs))<.5);assert(std::abs(db(band,30,fs))<.5);
  auto weakA=s,weakB=t;for(size_t i=0;i<weakA.mag.size();++i)if(i+83>=12000&&i+83<=18000){weakA.mag[i]=.03;weakB.mag[i]=.06;}
  auto lowFloor=resomatcha::generate(weakA,weakB,fs,false,12,false,1,false,true,-60),highFloor=resomatcha::generate(weakA,weakB,fs,false,12,false,1,false,true,-20);
  assert(db(lowFloor,15000,fs)>5&&db(highFloor,15000,fs)<1);
  auto gainTarget=t;gainTarget.volume=.2;auto gainOn=resomatcha::generate(s,gainTarget,fs,false,12,true,.5,false,true),gainOff=resomatcha::generate(s,gainTarget,fs,false,12,false,.5,false,true);assert(std::abs(db(gainOn,1000,fs)-db(gainOff,1000,fs)-10*std::log10(2.))<.01);
  std::cout<<"floor -60/-20 at 15kHz="<<db(lowFloor,15000,fs)<<'/'<<db(highFloor,15000,fs)<<'\n';
  auto stat=a;stat.observations=1;stat.hits.assign(stat.mag.size(),1);stat.m2.assign(stat.mag.size(),0);auto untrusted=resomatcha::generate(stat,b,fs,false,12,false,1,true,true);assert(std::abs(db(untrusted,1000,fs))<1);
 }
 assert(resomatcha::generate(s,t,48000,true,12,false).h==resomatcha::generate(s,t,48000,true,12,false,1,false,true).h);
 bool bad=false;try{resomatcha::generate(s,t,48000,false,12,false,1,false,true,-90);}catch(const std::runtime_error&){bad=true;}assert(bad);
 resomatcha::Profile disjoint{.1,resomatcha::Vec(4,1),1000,1},shortProfile{.1,resomatcha::Vec(4,1),83,1};bad=false;try{resomatcha::generate(disjoint,shortProfile,48000,false,12,false,1,false,true);}catch(const std::runtime_error&){bad=true;}assert(bad);
 std::cout<<"regularization PASS\n";
}
