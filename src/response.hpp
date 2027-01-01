#pragma once
#include <array>
#include <complex>
#include <cmath>
#include <algorithm>
namespace resomatcha::response {
// PiPedal's plot accepts four header floats followed by linear magnitudes
// at logarithmically spaced frequencies. Match its bin/n x-coordinate.
constexpr unsigned bins=192;
constexpr float fmin=20.f,fmax=20000.f,top=36.f,bottom=-48.f;
using Curve=std::array<std::complex<double>,bins>;
using Plot=std::array<float,bins+4>;
inline double frequency(unsigned i){return fmin*std::pow(double(fmax/fmin),double(i)/bins);}
inline Curve unity(){Curve c; c.fill({1,0});return c;}
// Non-realtime only: actual truncated Float32 coefficients, not a model curve.
inline Curve measure(const float* h,unsigned n,double rate){Curve c{};for(unsigned i=0;i<bins;++i){auto w=std::polar(1.,-2*3.14159265358979323846*frequency(i)/rate);std::complex<double> z=0;for(unsigned j=n;j>0;--j)z=z*w+double(h[j-1]);c[i]=z;}return c;}
inline Plot plot(const Curve& c,double mix,double gain){Plot p{};p[0]=fmin;p[1]=fmax;p[2]=top;p[3]=bottom;for(unsigned i=0;i<bins;++i)p[i+4]=float(gain*std::abs((1.-mix)+mix*c[i]));return p;}
}
