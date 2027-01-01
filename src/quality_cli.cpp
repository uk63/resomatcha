#include "dsp_cli.hpp"
#include "core.hpp"
#include <iostream>
#include <iomanip>
#include <locale>
#include <string_view>
namespace resomatcha::cli {
int run_quality(int argc,char** argv){
 if(argc==2&&(std::string_view(argv[1])=="--help"||std::string_view(argv[1])=="-h")){
  std::cout<<"usage: resomatcha-dsp quality positional.gtprofile > quality.csv\n";
  return 0;
 }
 if(argc!=2){std::cerr<<"usage: resomatcha-dsp quality positional.gtprofile > quality.csv\n";return 2;}
 try{auto report=resomatcha::diagnose_guided(resomatcha::load_guided(argv[1]));std::cout.imbue(std::locale::classic());std::cout<<std::setprecision(10)<<"position,string,fret,midi,observations,repeat_coverage,relative_spread,recommended,measured_coverage_100_8000\n";for(unsigned i=0;i<36;++i){auto q=report.positions[i];std::cout<<i+1<<','<<6-i/6<<','<<i%6<<','<<resomatcha::guided_midi(i)<<','<<q.observations<<','<<q.repeatCoverage<<',';if(q.relativeSpread>=0)std::cout<<q.relativeSpread;std::cout<<','<<(report.recommended==i+1?1:0)<<','<<q.measuredCoverage<<'\n';}return 0;}catch(const std::exception& e){std::cerr<<e.what()<<'\n';return 1;}
}
}
