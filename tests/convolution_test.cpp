#include "convolution.hpp"
#include <random>
#include <vector>
#include <iostream>
#include <chrono>
#include <cassert>
#include <iomanip>
using namespace resomatcha::rt;
float oracle(const std::vector<float>& x,const std::vector<float>& h,unsigned i){double y=0;for(unsigned j=0;j<h.size()&&j<=i;++j)y+=double(x[i-j])*h[j];return float(y);}
int main(){std::mt19937 rng(91);std::uniform_real_distribution<float> dist(-1,1);std::vector<float>x(24000);for(auto&v:x)v=dist(rng);double worst=0;for(unsigned n:{1,63,127,128,129,255,256,257,512,1024,2048,8192}){Engine e;Bank b;std::vector<float>h(n);for(auto&v:h)v=dist(rng)/std::sqrt(float(n));b.prepare(h.data(),n,e.fft);double mx=0,ss=0;for(unsigned i=0;i<x.size();++i){e.push(x[i]);float y=e.sample(b,0);e.advance(b,0);double d=y-oracle(x,h,i);mx=std::max(mx,std::abs(d));ss+=d*d;}worst=std::max(worst,mx);std::cout<<"length="<<n<<" max="<<mx<<" rms="<<std::sqrt(ss/x.size())<<'\n';assert(mx<2e-5);}
 // Impulses at all important boundaries, including full-history wrap.
 for(unsigned k:{0,127,128,129,255,256,8191}){Engine e;Bank b;std::vector<float>h(N);h[k]=1;b.prepare(h.data(),N,e.fft);for(unsigned i=0;i<N+256;++i){e.push(i==0?1.f:0.f);assert(std::abs(e.sample(b,0)-(i==k?1.f:0.f))<2e-6);e.advance(b,0);}}
 // New bank installed mid-block, with nonzero signal history from before installation.
 Engine e;Bank a,b;std::vector<float> h1(8192),h2(8192);for(auto&v:h1)v=dist(rng)/100;for(auto&v:h2)v=dist(rng)/100;a.prepare(h1.data(),h1.size(),e.fft);b.prepare(h2.data(),h2.size(),e.fft);unsigned at=9027,duration=960;double mx=0;for(unsigned i=0;i<x.size();++i){if(i==at)e.refresh(b,1);e.push(x[i]);float alpha=std::clamp((float(i)-at)/duration,0.f,1.f);float y=i<at?e.sample(a,0):i<at+duration?(1-alpha)*e.sample(a,0)+alpha*e.sample(b,1):e.sample(b,1);float want=(1-alpha)*oracle(x,h1,i)+alpha*oracle(x,h2,i);mx=std::max(mx,double(std::abs(y-want)));if(i<at)e.advance(a,0);else if(i<at+duration)e.advance(a,0,&b);else e.advance(b,1);}std::cout<<"mid-block 8192->8192 transition max="<<mx<<"\n";assert(mx<2e-5);e.reset();e.push(0);assert(e.sample(b,1)==0);std::cout<<"PASS worst="<<worst<<"\n";
}
