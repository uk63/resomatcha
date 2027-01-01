#pragma once
#include <array>
#include <algorithm>
#include <complex>
#include <cmath>
#include <cstdint>
#include <stdexcept>
#if defined(__ARM_NEON)
#include <arm_neon.h>
#elif defined(__SSE2__)
#include <emmintrin.h>
#endif
namespace resomatcha::rt {
constexpr unsigned N=8192, B=128, F=2*B, K=B+1, PARTS=N/B-1;
using C=std::complex<float>;
using Spectrum=std::array<C,K>;
using Frame=std::array<C,F>;
struct FFT {
 std::array<C,F/2> tw{};std::array<unsigned,F> rev{};
 FFT(){for(unsigned i=0;i<F/2;++i){double a=-2*3.14159265358979323846*i/F;tw[i]={float(std::cos(a)),float(std::sin(a))};}for(unsigned i=0;i<F;++i){unsigned j=i,r=0;for(unsigned n=F;n>1;n>>=1){r=(r<<1)|(j&1);j>>=1;}rev[i]=r;}}
 void transform(Frame& a,bool inverse)const noexcept{for(unsigned i=0;i<F;++i)if(i<rev[i])std::swap(a[i],a[rev[i]]);for(unsigned l=2;l<=F;l*=2)for(unsigned i=0;i<F;i+=l)for(unsigned j=0;j<l/2;++j){C u=a[i+j],w=tw[j*F/l];if(inverse)w=std::conj(w);C v=a[i+j+l/2]*w;a[i+j]=u+v;a[i+j+l/2]=u-v;}if(inverse)for(auto& x:a)x*=1.f/F;}
};
struct Bank {
 std::array<float,B> head{};std::array<Spectrum,PARTS> parts{};unsigned n=1, count=0;
 Bank(){head[0]=1;}
 void prepare(const float* h,unsigned length,const FFT& fft){if(!length||length>N)throw std::invalid_argument("IR length");n=length;head.fill(0);std::copy_n(h,std::min(B,n),head.begin());count=(n+B-1)/B-1;for(unsigned p=0;p<count;++p){Frame a{};unsigned offset=(p+1)*B;for(unsigned i=0;i<std::min(B,n-offset);++i)a[i]=h[offset+i];fft.transform(a,false);std::copy_n(a.begin(),K,parts[p].begin());}}
};
inline float dot(const float* x,const float* h,unsigned n)noexcept{
 float s=0;unsigned j=0;
#if defined(__ARM_NEON)
 float32x4_t a=vdupq_n_f32(0),b=a;for(;j+8<=n;j+=8){a=vmlaq_f32(a,vld1q_f32(x+j),vld1q_f32(h+j));b=vmlaq_f32(b,vld1q_f32(x+j+4),vld1q_f32(h+j+4));}a=vaddq_f32(a,b);float v[4];vst1q_f32(v,a);s=v[0]+v[1]+v[2]+v[3];
#elif defined(__SSE2__)
 __m128 a=_mm_setzero_ps(),b=a;for(;j+8<=n;j+=8){a=_mm_add_ps(a,_mm_mul_ps(_mm_loadu_ps(x+j),_mm_loadu_ps(h+j)));b=_mm_add_ps(b,_mm_mul_ps(_mm_loadu_ps(x+j+4),_mm_loadu_ps(h+j+4)));}float v[4];_mm_storeu_ps(v,_mm_add_ps(a,b));s=v[0]+v[1]+v[2]+v[3];
#endif
 for(;j<n;++j)s+=x[j]*h[j];
 return s;
}
// Overlap-save: at block k end, X[k] = FFT([block k-1, block k]).
// Tail partition p (offset (p+1)*B) uses X[k-p] for output block k+1.
// Head runs sample-by-sample: no extra buffering latency. All input spectra
// are shared, including before a bank is installed, so mid-block switches work.
struct Engine {
 FFT fft;std::array<Spectrum,PARTS> fdl{};std::array<float,F> input{};std::array<float,2*B> history{};
 std::array<std::array<float,B>,2> tail{};unsigned headPos=0,blockPos=0,latest=PARTS-1;
 void reset()noexcept{for(auto& x:fdl)x.fill({});input.fill(0);history.fill(0);for(auto& x:tail)x.fill(0);headPos=blockPos=0;latest=PARTS-1;}
 void push(float x)noexcept{headPos=(headPos-1)&(B-1);history[headPos]=history[headPos+B]=x;input[B+blockPos]=x;}
 float sample(const Bank& bank,unsigned slot)const noexcept{return dot(history.data()+headPos,bank.head.data(),std::min(B,bank.n))+tail[slot][blockPos];}
 void refresh(const Bank& bank,unsigned slot)noexcept{auto& out=tail[slot];if(!bank.count){out.fill(0);return;}Frame a{};unsigned ix=latest;for(unsigned p=0;p<bank.count;++p){auto& x=fdl[ix];auto& h=bank.parts[p];for(unsigned j=0;j<K;++j)a[j]+=x[j]*h[j];ix=ix?ix-1:PARTS-1;}for(unsigned j=1;j<B;++j)a[F-j]=std::conj(a[j]);fft.transform(a,true);for(unsigned j=0;j<B;++j)out[j]=a[B+j].real();}
 void advance(const Bank& active,unsigned slot,const Bank* next=nullptr)noexcept{if(++blockPos!=B)return;blockPos=0;Frame a;for(unsigned j=0;j<F;++j)a[j]=input[j];fft.transform(a,false);latest=(latest+1)%PARTS;std::copy_n(a.begin(),K,fdl[latest].begin());std::copy_n(input.begin()+B,B,input.begin());refresh(active,slot);if(next)refresh(*next,1-slot);}
};
}
