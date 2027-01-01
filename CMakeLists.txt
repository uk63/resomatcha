cmake_minimum_required(VERSION 3.21)
project(ResoMatcha VERSION 1.0.0 LANGUAGES CXX)
set(RESOMATCHA_RELEASE_LABEL "1.0.0")
set(CMAKE_CXX_STANDARD 20)
set(CMAKE_POSITION_INDEPENDENT_CODE ON)
option(RESOMATCHA_REQUIRE_LV2_SDK "Reject development fallback LV2 ABI" OFF)
if(RESOMATCHA_REQUIRE_LV2_SDK)
 add_compile_definitions(RESOMATCHA_REQUIRE_LV2_SDK=1)
endif()
find_package(OpenSSL REQUIRED COMPONENTS Crypto)
add_library(resomatcha_core STATIC src/core.cpp src/capture.cpp)
add_executable(resomatcha-dsp src/dsp_main.cpp src/cli.cpp src/capture_cli.cpp src/quality_cli.cpp src/wav_input.cpp)
target_link_libraries(resomatcha-dsp PRIVATE resomatcha_core)
add_library(resomatcha MODULE src/plugin.cpp)
target_link_libraries(resomatcha PRIVATE resomatcha_core OpenSSL::Crypto)
set_target_properties(resomatcha PROPERTIES PREFIX "" LIBRARY_OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}/ResoMatcha.lv2")
foreach(ttl IN ITEMS manifest.ttl plugin.ttl)
 configure_file("bundle/${ttl}" "${CMAKE_BINARY_DIR}/ResoMatcha.lv2/${ttl}" COPYONLY)
endforeach()
if(NOT DEFINED CMAKE_INSTALL_LIBEXECDIR)
 set(CMAKE_INSTALL_LIBEXECDIR "libexec/resomatcha" CACHE PATH "Program executables (libexec/resomatcha)")
endif()
include(GNUInstallDirs)
set(RESOMATCHA_LV2_DIR "${CMAKE_INSTALL_LIBDIR}/lv2" CACHE STRING "Install directory for LV2 plugin bundle")
set(RESOMATCHA_AUDIO_CTL_EXEC_PATH "" CACHE STRING "Canonical root-owned path inside installed resomatcha-audio-ctl")
option(RESOMATCHA_BUILD_STUDIO "Build Go resomatcha-studio server" ON)
option(RESOMATCHA_BUILD_CLI "Build Go resomatcha CLI and shell completions" ${RESOMATCHA_BUILD_STUDIO})
option(RESOMATCHA_INSTALL_PIPEDAL_HELPER "Include privileged PiPedal audio control helper in default cmake --install" OFF)
set(_resomatcha_audio_ctl_target "${RESOMATCHA_AUDIO_CTL_EXEC_PATH}")
if(_resomatcha_audio_ctl_target STREQUAL "")
 set(_resomatcha_audio_ctl_target "${CMAKE_INSTALL_FULL_LIBEXECDIR}/resomatcha-audio-ctl")
endif()
cmake_path(NORMAL_PATH _resomatcha_audio_ctl_target)
file(RELATIVE_PATH libexec_rel "${CMAKE_INSTALL_FULL_BINDIR}" "${CMAKE_INSTALL_FULL_LIBEXECDIR}")
if(RESOMATCHA_BUILD_STUDIO)
 set(_resomatcha_pipedal_exclude)
 if(NOT RESOMATCHA_INSTALL_PIPEDAL_HELPER)
  set(_resomatcha_pipedal_exclude EXCLUDE_FROM_ALL)
 endif()
 set(_resomatcha_audio_ctl_generated "${CMAKE_BINARY_DIR}/generated/resomatcha-audio-ctl")
 set(_resomatcha_audio_ctl_check_script "${CMAKE_BINARY_DIR}/generated/verify-audio-ctl-install.cmake")
 set_property(DIRECTORY APPEND PROPERTY CMAKE_CONFIGURE_DEPENDS "${CMAKE_CURRENT_SOURCE_DIR}/tools/resomatcha-audio-ctl")
 file(READ "${CMAKE_CURRENT_SOURCE_DIR}/tools/resomatcha-audio-ctl" _resomatcha_audio_ctl_content)
 string(REPLACE "/usr/libexec/resomatcha/resomatcha-audio-ctl" "${_resomatcha_audio_ctl_target}"
  _resomatcha_audio_ctl_installed "${_resomatcha_audio_ctl_content}")
 file(WRITE "${_resomatcha_audio_ctl_generated}" "${_resomatcha_audio_ctl_installed}")
 set(_resomatcha_ctl_verify_tpl [[
set(_expected [=[@EXPECTED@]=])
set(_libexec [=[@LIBEXEC@]=])
set(_generated [=[@GENERATED@]=])
if(IS_ABSOLUTE "${_libexec}")
 set(_actual "${_libexec}/resomatcha-audio-ctl")
else()
 set(_actual "${CMAKE_INSTALL_PREFIX}/${_libexec}/resomatcha-audio-ctl")
endif()
cmake_path(NORMAL_PATH _expected)
cmake_path(NORMAL_PATH _actual)
if(NOT IS_ABSOLUTE "${_expected}" OR "${_expected}" MATCHES "(^|/)\\.\\.(/|$)" OR NOT "${_expected}" MATCHES "^/[A-Za-z0-9_./+-]+$")
 message(FATAL_ERROR "Refusing to install resomatcha-audio-ctl: configured sudo target '${_expected}' must be a clean absolute path without whitespace or shell metacharacters.")
endif()
if(NOT _actual STREQUAL _expected)
 message(FATAL_ERROR "Refusing to install resomatcha-audio-ctl: install path '${_actual}' does not match configured sudo target '${_expected}'. Reconfigure CMake with matching -DCMAKE_INSTALL_PREFIX (and -DCMAKE_INSTALL_LIBEXECDIR) instead of overriding --prefix at install time.")
endif()
if(NOT EXISTS "${_generated}")
 message(FATAL_ERROR "Generated audio control helper is missing: ${_generated}")
endif()
file(READ "${_generated}" _ctl_content)
string(FIND "${_ctl_content}" "exec /usr/bin/sudo -n -- ${_expected} \"\$1\"" _ctl_match)
if(_ctl_match EQUAL -1)
 message(FATAL_ERROR "Refusing to install resomatcha-audio-ctl: internal sudo target does not match '${_expected}'.")
endif()
]])
 string(REPLACE "@EXPECTED@" "${_resomatcha_audio_ctl_target}" _resomatcha_ctl_verify "${_resomatcha_ctl_verify_tpl}")
 string(REPLACE "@LIBEXEC@" "${CMAKE_INSTALL_LIBEXECDIR}" _resomatcha_ctl_verify "${_resomatcha_ctl_verify}")
 string(REPLACE "@GENERATED@" "${_resomatcha_audio_ctl_generated}" _resomatcha_ctl_verify "${_resomatcha_ctl_verify}")
 file(WRITE "${_resomatcha_audio_ctl_check_script}" "${_resomatcha_ctl_verify}")
 # Validate before any component copies files so mismatched prefixes fail cleanly up front.
 install(SCRIPT "${_resomatcha_audio_ctl_check_script}" COMPONENT PiPedal ${_resomatcha_pipedal_exclude})
endif()
if(RESOMATCHA_BUILD_STUDIO OR RESOMATCHA_BUILD_CLI)
 find_program(GO_EXECUTABLE go REQUIRED)
 execute_process(
  COMMAND "${GO_EXECUTABLE}" env GOHOSTOS
  OUTPUT_VARIABLE _resomatcha_go_host_os
  OUTPUT_STRIP_TRAILING_WHITESPACE
 )
 execute_process(
  COMMAND "${GO_EXECUTABLE}" env GOHOSTARCH
  OUTPUT_VARIABLE _resomatcha_go_host_arch
  OUTPUT_STRIP_TRAILING_WHITESPACE
 )
endif()
if(RESOMATCHA_BUILD_CLI)
 set(_go_root "${CMAKE_CURRENT_SOURCE_DIR}")
 set(_cli_out "${CMAKE_BINARY_DIR}/resomatcha")
 file(GLOB_RECURSE _cli_sources CONFIGURE_DEPENDS
  "${_go_root}/cmd/resomatcha/*.go"
  "${_go_root}/internal/dsp/*.go"
  "${_go_root}/internal/library/*.go")
 list(FILTER _cli_sources EXCLUDE REGEX "_test[.]go$")
 add_custom_command(
  OUTPUT "${_cli_out}"
  COMMAND ${CMAKE_COMMAND} -E env CGO_ENABLED=0 ${GO_EXECUTABLE} build
   -trimpath -buildvcs=false
   "-ldflags=-buildid= -X 'github.com/uk63/resomatcha/internal/dsp.DefaultLibexecRel=${libexec_rel}'"
   -o "${_cli_out}" ./cmd/resomatcha
  WORKING_DIRECTORY "${_go_root}"
  DEPENDS "${_go_root}/go.mod" ${_cli_sources}
  VERBATIM
  COMMENT "Building resomatcha CLI (Go)"
 )
 set(_comp_dir "${CMAKE_BINARY_DIR}/completions")
 set(_comp_bash "${_comp_dir}/bash/resomatcha")
 set(_comp_zsh "${_comp_dir}/zsh/_resomatcha")
 set(_comp_fish "${_comp_dir}/fish/resomatcha.fish")
 set(_gen_comp_script "${CMAKE_BINARY_DIR}/generated/gen-completions.cmake")
 file(WRITE "${_gen_comp_script}" [[
set(_go_os "$ENV{GOOS}")
set(_go_arch "$ENV{GOARCH}")
set(_use_bin "${TARGET_BIN}")
set(_cleanup_host FALSE)
if((NOT _go_os STREQUAL "" AND NOT _go_os STREQUAL "${GO_HOST_OS}") OR
   (NOT _go_arch STREQUAL "" AND NOT _go_arch STREQUAL "${GO_HOST_ARCH}"))
 set(_use_bin "${OUT_DIR}/._resomatcha_host_gen")
 set(_cleanup_host TRUE)
 execute_process(
  COMMAND "${CMAKE_COMMAND}" -E env CGO_ENABLED=0 "GOOS=${GO_HOST_OS}" "GOARCH=${GO_HOST_ARCH}"
   "${GO_EXECUTABLE}" build -trimpath -buildvcs=false -ldflags=-buildid= -o "${_use_bin}" ./cmd/resomatcha
  WORKING_DIRECTORY "${SRC_DIR}"
  RESULT_VARIABLE _rc
 )
 if(NOT _rc EQUAL 0)
  message(FATAL_ERROR "Failed to build host-native completion generator (rc=${_rc})")
 endif()
endif()
file(MAKE_DIRECTORY "${OUT_DIR}/bash" "${OUT_DIR}/zsh" "${OUT_DIR}/fish")
foreach(_pair IN ITEMS "bash;bash/resomatcha" "zsh;zsh/_resomatcha" "fish;fish/resomatcha.fish")
 list(GET _pair 0 _sh)
 list(GET _pair 1 _rel)
 execute_process(
  COMMAND "${_use_bin}" completion "${_sh}"
  OUTPUT_VARIABLE _out
  RESULT_VARIABLE _rc
 )
 if(NOT _rc EQUAL 0)
  if(_cleanup_host)
   file(REMOVE "${_use_bin}")
  endif()
  message(FATAL_ERROR "Failed to generate ${_sh} completion (rc=${_rc})")
 endif()
 file(WRITE "${OUT_DIR}/${_rel}" "${_out}")
endforeach()
if(_cleanup_host)
 file(REMOVE "${_use_bin}")
endif()
]])
 add_custom_command(
  OUTPUT "${_comp_bash}" "${_comp_zsh}" "${_comp_fish}"
  COMMAND ${CMAKE_COMMAND}
   "-DGO_EXECUTABLE=${GO_EXECUTABLE}"
   "-DGO_HOST_OS=${_resomatcha_go_host_os}"
   "-DGO_HOST_ARCH=${_resomatcha_go_host_arch}"
   "-DSRC_DIR=${_go_root}"
   "-DTARGET_BIN=${_cli_out}"
   "-DOUT_DIR=${_comp_dir}"
   -P "${_gen_comp_script}"
  DEPENDS "${_cli_out}" "${_gen_comp_script}"
  VERBATIM
  COMMENT "Generating static Bash, Zsh, and Fish completions for resomatcha"
 )
 add_custom_target(resomatcha_cli ALL DEPENDS "${_cli_out}" "${_comp_bash}" "${_comp_zsh}" "${_comp_fish}")
 install(PROGRAMS "${_cli_out}" DESTINATION ${CMAKE_INSTALL_BINDIR} COMPONENT CLI)
 install(FILES "${_comp_bash}" DESTINATION "${CMAKE_INSTALL_DATADIR}/bash-completion/completions" COMPONENT CLI)
 install(FILES "${_comp_zsh}" DESTINATION "${CMAKE_INSTALL_DATADIR}/zsh/vendor-completions" COMPONENT CLI)
 install(FILES "${_comp_fish}" DESTINATION "${CMAKE_INSTALL_DATADIR}/fish/vendor_completions.d" COMPONENT CLI)
endif()
if(RESOMATCHA_BUILD_STUDIO)
 set(_go_root "${CMAKE_CURRENT_SOURCE_DIR}")
 set(_studio_out "${CMAKE_BINARY_DIR}/resomatcha-studio")
 file(GLOB_RECURSE _studio_sources CONFIGURE_DEPENDS
  "${_go_root}/cmd/resomatcha-studio/*.go"
  "${_go_root}/internal/*.go"
  "${_go_root}/studio/*.go"
  "${_go_root}/studio/static/*")
 list(FILTER _studio_sources EXCLUDE REGEX "_test[.]go$")
 add_custom_command(
  OUTPUT "${_studio_out}"
  COMMAND ${CMAKE_COMMAND} -E env CGO_ENABLED=0 ${GO_EXECUTABLE} build
   -trimpath -buildvcs=false
   "-ldflags=-buildid= -X 'main.ctlDir=${libexec_rel}' -X 'github.com/uk63/resomatcha/internal/dsp.DefaultLibexecRel=${libexec_rel}'"
   -o "${_studio_out}" ./cmd/resomatcha-studio
  WORKING_DIRECTORY "${_go_root}"
  DEPENDS "${_go_root}/go.mod" ${_studio_sources}
  VERBATIM
  COMMENT "Building resomatcha-studio (Go)"
 )
 add_custom_target(resomatcha_studio ALL DEPENDS "${_studio_out}")
 install(PROGRAMS "${_studio_out}" DESTINATION ${CMAKE_INSTALL_BINDIR} COMPONENT Studio)
 # Keep standalone build trees runnable outside the source directory.
 if(NOT CMAKE_BINARY_DIR STREQUAL "${CMAKE_CURRENT_SOURCE_DIR}/build")
  configure_file(tools/resomatcha-audio-ctl "${CMAKE_BINARY_DIR}/resomatcha-audio-ctl" COPYONLY)
 endif()
endif()
install(TARGETS resomatcha LIBRARY DESTINATION "${RESOMATCHA_LV2_DIR}/ResoMatcha.lv2" COMPONENT LV2)
install(FILES bundle/manifest.ttl bundle/plugin.ttl DESTINATION "${RESOMATCHA_LV2_DIR}/ResoMatcha.lv2" COMPONENT LV2)
install(TARGETS resomatcha-dsp RUNTIME DESTINATION ${CMAKE_INSTALL_LIBEXECDIR} COMPONENT CLI)
if(RESOMATCHA_BUILD_STUDIO)
 install(PROGRAMS "${_resomatcha_audio_ctl_generated}" DESTINATION ${CMAKE_INSTALL_LIBEXECDIR} COMPONENT PiPedal ${_resomatcha_pipedal_exclude})
endif()
include(CTest)
if(BUILD_TESTING)
 add_executable(resomatcha-host-test tests/host_test.cpp)
 target_include_directories(resomatcha-host-test PRIVATE src)
 target_compile_options(resomatcha-host-test PRIVATE -UNDEBUG)
 target_link_libraries(resomatcha-host-test PRIVATE ${CMAKE_DL_LIBS})
 add_test(NAME mock_host COMMAND resomatcha-host-test $<TARGET_FILE:resomatcha>)
 add_executable(resomatcha-pipedal-state-test tests/pipedal_state_test.cpp)
 target_include_directories(resomatcha-pipedal-state-test PRIVATE src)
 target_compile_options(resomatcha-pipedal-state-test PRIVATE -UNDEBUG)
 target_link_libraries(resomatcha-pipedal-state-test PRIVATE ${CMAKE_DL_LIBS} OpenSSL::Crypto)
 add_test(NAME pipedal_state COMMAND resomatcha-pipedal-state-test $<TARGET_FILE:resomatcha> ${CMAKE_CURRENT_SOURCE_DIR}/bundle/plugin.ttl)
endif()
if(BUILD_TESTING)
 add_executable(resomatcha-convolution-test tests/convolution_test.cpp)
 target_include_directories(resomatcha-convolution-test PRIVATE src)
 target_compile_options(resomatcha-convolution-test PRIVATE -UNDEBUG)
 add_test(NAME convolution COMMAND resomatcha-convolution-test)
 add_executable(resomatcha-benchmark-rt tests/benchmark_rt.cpp)
 target_include_directories(resomatcha-benchmark-rt PRIVATE src)
endif()
if(BUILD_TESTING)
 find_package(Threads REQUIRED)
 add_executable(resomatcha-threaded-host-test tests/threaded_host_test.cpp)
 target_include_directories(resomatcha-threaded-host-test PRIVATE src)
 target_compile_options(resomatcha-threaded-host-test PRIVATE -UNDEBUG)
 target_link_libraries(resomatcha-threaded-host-test PRIVATE ${CMAKE_DL_LIBS} Threads::Threads resomatcha_core)
 add_test(NAME threaded_host COMMAND resomatcha-threaded-host-test $<TARGET_FILE:resomatcha>)
 set_tests_properties(mock_host threaded_host PROPERTIES RUN_SERIAL TRUE)
 # Both hosts create same-named profile fixtures. Isolate them even on parallel runners.
 foreach(host_case IN ITEMS mock_host threaded_host)
  file(MAKE_DIRECTORY "${CMAKE_BINARY_DIR}/fixtures/${host_case}")
  set_tests_properties(${host_case} PROPERTIES WORKING_DIRECTORY "${CMAKE_BINARY_DIR}/fixtures/${host_case}")
 endforeach()
endif()
if(BUILD_TESTING)
 add_executable(resomatcha-capture-test tests/capture_test.cpp)
 target_link_libraries(resomatcha-capture-test PRIVATE resomatcha_core)
 target_include_directories(resomatcha-capture-test PRIVATE src)
 target_compile_options(resomatcha-capture-test PRIVATE -UNDEBUG)
 add_test(NAME native_capture COMMAND resomatcha-capture-test)
endif()
# Synthetic plain-text profile compatibility checks.
if(BUILD_TESTING)
 add_executable(resomatcha-xt-roundtrip tests/xt_roundtrip.cpp)
 target_link_libraries(resomatcha-xt-roundtrip PRIVATE resomatcha_core)
 target_include_directories(resomatcha-xt-roundtrip PRIVATE src)
endif()
if(BUILD_TESTING)
 add_executable(resomatcha-morph-test tests/morph_test.cpp)
 target_link_libraries(resomatcha-morph-test PRIVATE resomatcha_core)
 target_include_directories(resomatcha-morph-test PRIVATE src)
 target_compile_options(resomatcha-morph-test PRIVATE -UNDEBUG)
 add_test(NAME spectral_morph COMMAND resomatcha-morph-test)
 target_link_libraries(resomatcha-host-test PRIVATE resomatcha_core)
endif()
if(BUILD_TESTING)
 add_executable(resomatcha-statistics-test tests/statistics_test.cpp)
 target_include_directories(resomatcha-statistics-test PRIVATE src)
 target_compile_options(resomatcha-statistics-test PRIVATE -UNDEBUG)
 target_link_libraries(resomatcha-statistics-test PRIVATE resomatcha_core)
 add_test(NAME statistics COMMAND resomatcha-statistics-test)
endif()
if(BUILD_TESTING)
 add_executable(resomatcha-profile-cache-test tests/profile_cache_test.cpp)
 target_link_libraries(resomatcha-profile-cache-test PRIVATE resomatcha_core OpenSSL::Crypto)
 target_include_directories(resomatcha-profile-cache-test PRIVATE src)
 target_compile_options(resomatcha-profile-cache-test PRIVATE -UNDEBUG)
 add_test(NAME profile_cache COMMAND resomatcha-profile-cache-test)
 add_executable(resomatcha-prepared-cache-test tests/prepared_cache_test.cpp)
 target_link_libraries(resomatcha-prepared-cache-test PRIVATE resomatcha_core OpenSSL::Crypto)
 target_include_directories(resomatcha-prepared-cache-test PRIVATE src)
 target_compile_options(resomatcha-prepared-cache-test PRIVATE -UNDEBUG)
 add_test(NAME prepared_cache COMMAND resomatcha-prepared-cache-test)
endif()
if(BUILD_TESTING)
 add_executable(resomatcha-quality-test tests/quality_test.cpp)
 target_link_libraries(resomatcha-quality-test PRIVATE resomatcha_core OpenSSL::Crypto)
 target_include_directories(resomatcha-quality-test PRIVATE src)
 target_compile_options(resomatcha-quality-test PRIVATE -UNDEBUG)
 add_test(NAME positional_quality COMMAND resomatcha-quality-test)
endif()
if(BUILD_TESTING)
 add_executable(resomatcha-reference-xt-mix tests/reference_xt_mix.cpp)
 target_include_directories(resomatcha-reference-xt-mix PRIVATE src)
 target_link_libraries(resomatcha-reference-xt-mix PRIVATE resomatcha_core)
endif()
if(BUILD_TESTING)
 add_executable(resomatcha-regularized-test tests/regularized_test.cpp)
 target_link_libraries(resomatcha-regularized-test PRIVATE resomatcha_core)
 target_include_directories(resomatcha-regularized-test PRIVATE src)
 target_compile_options(resomatcha-regularized-test PRIVATE -UNDEBUG)
 add_test(NAME regularized_matching COMMAND resomatcha-regularized-test)
endif()
if(BUILD_TESTING)
 add_executable(resomatcha-noise-capture-test tests/noise_capture_test.cpp)
 target_link_libraries(resomatcha-noise-capture-test PRIVATE resomatcha_core)
 target_include_directories(resomatcha-noise-capture-test PRIVATE src)
 target_compile_options(resomatcha-noise-capture-test PRIVATE -UNDEBUG)
 add_test(NAME noise_capture COMMAND resomatcha-noise-capture-test)
endif()
if(BUILD_TESTING)
 add_executable(resomatcha-missing-test tests/missing_test.cpp)
 target_link_libraries(resomatcha-missing-test PRIVATE resomatcha_core OpenSSL::Crypto)
 target_compile_options(resomatcha-missing-test PRIVATE -UNDEBUG)
 target_include_directories(resomatcha-missing-test PRIVATE src)
 add_test(NAME missing_frequency_support COMMAND resomatcha-missing-test)
endif()
if(BUILD_TESTING)
 add_executable(resomatcha-dsp-correctness-test tests/dsp_correctness_test.cpp)
 target_link_libraries(resomatcha-dsp-correctness-test PRIVATE resomatcha_core)
 target_include_directories(resomatcha-dsp-correctness-test PRIVATE src)
 target_compile_options(resomatcha-dsp-correctness-test PRIVATE -UNDEBUG)
 add_test(NAME dsp_correctness COMMAND resomatcha-dsp-correctness-test)
endif()
if(BUILD_TESTING)
 add_executable(resomatcha-instrument-test tests/instrument_test.cpp)
 target_include_directories(resomatcha-instrument-test PRIVATE src)
 target_link_libraries(resomatcha-instrument-test PRIVATE resomatcha_core)
 target_compile_options(resomatcha-instrument-test PRIVATE -UNDEBUG)
 add_test(NAME instrument_capture COMMAND resomatcha-instrument-test)
endif()
if(BUILD_TESTING)
 add_executable(resomatcha-qualification-rt tests/qualification_rt.cpp)
 target_include_directories(resomatcha-qualification-rt PRIVATE src)
endif()
if(BUILD_TESTING AND CMAKE_SYSTEM_NAME STREQUAL "Linux")
 add_executable(resomatcha-qualification-host tests/qualification_host.cpp)
 target_include_directories(resomatcha-qualification-host PRIVATE src)
 target_link_libraries(resomatcha-qualification-host PRIVATE ${CMAKE_DL_LIBS})
 add_test(NAME host_switch_timing_smoke COMMAND resomatcha-qualification-host $<TARGET_FILE:resomatcha> 4)
 set_tests_properties(host_switch_timing_smoke PROPERTIES RUN_SERIAL TRUE)
endif()
if(BUILD_TESTING)
 add_executable(resomatcha-profile-digest-test tests/profile_digest_test.cpp)
 target_include_directories(resomatcha-profile-digest-test PRIVATE src)
 target_link_libraries(resomatcha-profile-digest-test PRIVATE OpenSSL::Crypto)
 target_compile_options(resomatcha-profile-digest-test PRIVATE -UNDEBUG)
 add_test(NAME profile_digest COMMAND resomatcha-profile-digest-test)
endif()
if(BUILD_TESTING AND RESOMATCHA_BUILD_STUDIO)
 add_test(NAME studio_recovery COMMAND ${GO_EXECUTABLE} test -count=1 ./...)
 set_tests_properties(studio_recovery PROPERTIES WORKING_DIRECTORY "${CMAKE_CURRENT_SOURCE_DIR}" LABELS Go)
endif()

if(BUILD_TESTING AND RESOMATCHA_BUILD_CLI)
 add_test(NAME library_cli COMMAND ${GO_EXECUTABLE} test -count=1 ./cmd/resomatcha ./internal/dsp ./internal/library)
 set_tests_properties(library_cli PROPERTIES WORKING_DIRECTORY "${CMAKE_CURRENT_SOURCE_DIR}" LABELS Go)
 # Exercise the binaries from this build, including out-of-tree builds.
 foreach(case IN ITEMS library_cli_compat library_integrity library_interop capture_metadata
         gtp3_interop gtp4_interop short_band_interop statistics_interop missing_bins_interop
         xt_roundtrip reference_xt_mix)
  add_test(NAME ${case} COMMAND ${GO_EXECUTABLE} test -tags=interop -count=1 ./tests/interop
   -args -case ${case} -cli "${CMAKE_BINARY_DIR}/resomatcha"
   -dsp $<TARGET_FILE:resomatcha-dsp>
   -xt $<TARGET_FILE:resomatcha-xt-roundtrip> -mix $<TARGET_FILE:resomatcha-reference-xt-mix>
   -flat "${CMAKE_CURRENT_SOURCE_DIR}/examples/flat.gtprofile")
  set_tests_properties(${case} PROPERTIES WORKING_DIRECTORY "${CMAKE_CURRENT_SOURCE_DIR}" LABELS "Go;Library")
 endforeach()
endif()

if(BUILD_TESTING AND (RESOMATCHA_BUILD_STUDIO OR RESOMATCHA_BUILD_CLI))
 # Black-box CLI, completions, audio-ctl, Studio API, live capture, and CMake install tests (Python-free).
 set(_cli_extra)
 if(RESOMATCHA_BUILD_CLI)
  list(APPEND _cli_extra -cli "${CMAKE_BINARY_DIR}/resomatcha" -completions "${CMAKE_BINARY_DIR}/completions")
 endif()
 if(RESOMATCHA_BUILD_STUDIO)
  list(APPEND _cli_extra -studio "${CMAKE_BINARY_DIR}/resomatcha-studio")
 endif()
 add_test(NAME cli_help COMMAND ${GO_EXECUTABLE} test -tags=integration -count=1 ./tests/integration
  -args -case cli_help -dsp $<TARGET_FILE:resomatcha-dsp>
  "-cli-enabled=$<BOOL:${RESOMATCHA_BUILD_CLI}>" ${_cli_extra})
 add_test(NAME cli_gain_safety COMMAND ${GO_EXECUTABLE} test -tags=integration -count=1 ./tests/integration
  -args -case cli_gain_safety -dsp $<TARGET_FILE:resomatcha-dsp> ${_cli_extra})
 add_test(NAME ir_output_integrity COMMAND ${GO_EXECUTABLE} test -tags=integration -count=1 ./tests/integration
  -args -case ir_output_integrity -dsp $<TARGET_FILE:resomatcha-dsp> ${_cli_extra})
 add_test(NAME wav_capture_cli COMMAND ${GO_EXECUTABLE} test -tags=integration -count=1 ./tests/integration
  -args -case wav_capture_cli -dsp $<TARGET_FILE:resomatcha-dsp> ${_cli_extra})
 add_test(NAME check_note_cli COMMAND ${GO_EXECUTABLE} test -tags=integration -count=1 ./tests/integration
  -args -case check_note_cli -dsp $<TARGET_FILE:resomatcha-dsp> ${_cli_extra})
 set_tests_properties(cli_help cli_gain_safety ir_output_integrity wav_capture_cli check_note_cli
  PROPERTIES WORKING_DIRECTORY "${CMAKE_CURRENT_SOURCE_DIR}" LABELS "Go;Integration")
 if(RESOMATCHA_BUILD_CLI)
  add_test(NAME cli_completion COMMAND ${GO_EXECUTABLE} test -tags=integration -count=1 ./tests/integration
   -args -case cli_completion -cli "${CMAKE_BINARY_DIR}/resomatcha" -completions "${CMAKE_BINARY_DIR}/completions")
  set_tests_properties(cli_completion PROPERTIES WORKING_DIRECTORY "${CMAKE_CURRENT_SOURCE_DIR}" LABELS "Go;Integration")
 endif()
 if(RESOMATCHA_BUILD_STUDIO)
  add_test(NAME audio_ctl COMMAND ${GO_EXECUTABLE} test -tags=integration -count=1 ./tests/integration
   -args -case audio_ctl -audio-ctl "${CMAKE_CURRENT_SOURCE_DIR}/tools/resomatcha-audio-ctl")
  add_test(NAME studio_install COMMAND ${GO_EXECUTABLE} test -tags=integration -count=1 ./tests/integration
   -args -case studio_install -cmake "${CMAKE_COMMAND}" -build "${CMAKE_BINARY_DIR}"
   -repo "${CMAKE_CURRENT_SOURCE_DIR}" -go "${GO_EXECUTABLE}"
   -prefix "${CMAKE_INSTALL_PREFIX}"
   -bindir "${CMAKE_INSTALL_BINDIR}" -libexecdir "${CMAKE_INSTALL_LIBEXECDIR}"
   -datadir "${CMAKE_INSTALL_DATADIR}"
   -lv2dir "${RESOMATCHA_LV2_DIR}" -config "$<CONFIG>"
   "-cli-enabled=$<BOOL:${RESOMATCHA_BUILD_CLI}>"
   "-pipedal-default=$<BOOL:${RESOMATCHA_INSTALL_PIPEDAL_HELPER}>"
   "-sdk-required=$<BOOL:${RESOMATCHA_REQUIRE_LV2_SDK}>")
  add_test(NAME studio_api COMMAND ${GO_EXECUTABLE} test -tags=integration -count=1 ./tests/integration
   -args -case studio_api -build "$<TARGET_FILE_DIR:resomatcha-dsp>" -dsp $<TARGET_FILE:resomatcha-dsp> ${_cli_extra})
  add_test(NAME live_capture_api COMMAND ${GO_EXECUTABLE} test -tags=integration -count=1 ./tests/integration
   -args -case live_capture_api -build "$<TARGET_FILE_DIR:resomatcha-dsp>" -repo "${CMAKE_CURRENT_SOURCE_DIR}")
  set_tests_properties(audio_ctl studio_install studio_api live_capture_api
   PROPERTIES WORKING_DIRECTORY "${CMAKE_CURRENT_SOURCE_DIR}" LABELS "Go;Integration")
 endif()
endif()

option(RESOMATCHA_UI_TESTS "Register Node.js Studio UI tests (requires node)" OFF)
if(BUILD_TESTING AND RESOMATCHA_UI_TESTS)
 find_program(NODE_EXECUTABLE node REQUIRED)
 add_test(NAME studio_ui_syntax COMMAND "${NODE_EXECUTABLE}" --check "${CMAKE_CURRENT_SOURCE_DIR}/studio/static/app.js")
 add_test(NAME studio_ui COMMAND "${NODE_EXECUTABLE}" "${CMAKE_CURRENT_SOURCE_DIR}/tests/studio_ui.cjs")
 add_test(NAME studio_countdown COMMAND "${NODE_EXECUTABLE}" "${CMAKE_CURRENT_SOURCE_DIR}/tests/countdown.cjs")
 set_tests_properties(studio_ui_syntax studio_ui studio_countdown PROPERTIES LABELS UI)
endif()

option(RESOMATCHA_FULL_VALIDATION "Register full Python/RDFLib/SciPy release validation tests" OFF)
if(BUILD_TESTING AND RESOMATCHA_FULL_VALIDATION)
 if(NOT RESOMATCHA_BUILD_CLI)
  message(FATAL_ERROR "RESOMATCHA_FULL_VALIDATION=ON requires RESOMATCHA_BUILD_CLI=ON")
 endif()
 find_package(Python3 REQUIRED COMPONENTS Interpreter)
 execute_process(
  COMMAND "${Python3_EXECUTABLE}" -c "import rdflib, numpy, scipy"
  RESULT_VARIABLE _resomatcha_py_deps_rc
  OUTPUT_QUIET
  ERROR_VARIABLE _resomatcha_py_deps_err
 )
 if(NOT _resomatcha_py_deps_rc EQUAL 0)
  message(FATAL_ERROR "RESOMATCHA_FULL_VALIDATION=ON requires Python modules rdflib, numpy, and scipy:\n${_resomatcha_py_deps_err}")
 endif()
 function(validation_python_test name script)
  set(script_path "${CMAKE_CURRENT_SOURCE_DIR}/tests/test_${script}.py")
  if(NOT EXISTS "${script_path}")
   message(FATAL_ERROR "Missing required full-validation test script: ${script_path}")
  endif()
  add_test(NAME ${name} COMMAND "${Python3_EXECUTABLE}" "${script_path}" ${ARGN})
  set_tests_properties(${name} PROPERTIES LABELS "Validation;Python")
 endfunction()
 validation_python_test(pipedal_metadata pipedal_metadata "${CMAKE_BINARY_DIR}/ResoMatcha.lv2/plugin.ttl")
 validation_python_test(qualification_validation qualification_validation)
 validation_python_test(live_acceptance live_acceptance)
 validation_python_test(package_validation package)
 validation_python_test(numeric_validation numeric "${CMAKE_BINARY_DIR}/resomatcha")
 validation_python_test(xt_bass_validation xt_bass "${CMAKE_BINARY_DIR}/resomatcha")
 validation_python_test(morph_response_validation morph_response "${CMAKE_BINARY_DIR}/resomatcha")
 validation_python_test(regularized_response_validation regularized_response "${CMAKE_BINARY_DIR}/resomatcha")
endif()
