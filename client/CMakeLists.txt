cmake_minimum_required(VERSION 3.21)
project(GTModManager VERSION 0.2.2 LANGUAGES CXX)

find_package(Qt6 6.4 REQUIRED COMPONENTS Widgets Network)

add_library(gtmodmanager_ui STATIC mainwindow.cpp mainwindow.h theme.h installerclient.cpp installerclient.h gameprofiles.cpp gameprofiles.h)
target_compile_features(gtmodmanager_ui PUBLIC cxx_std_17)
target_link_libraries(gtmodmanager_ui PUBLIC Qt6::Widgets Qt6::Network)
target_include_directories(gtmodmanager_ui PUBLIC .)

qt_add_executable(gtmodmanager WIN32 main.cpp)
target_link_libraries(gtmodmanager PRIVATE gtmodmanager_ui)
target_compile_definitions(gtmodmanager PRIVATE GTMODMANAGER_VERSION="${PROJECT_VERSION}")

include(CTest)
if(BUILD_TESTING)
    qt_add_executable(desktop_smoke tests/smoke.cpp)
    target_link_libraries(desktop_smoke PRIVATE gtmodmanager_ui)
    add_test(NAME desktop_smoke COMMAND desktop_smoke)
    set_tests_properties(desktop_smoke PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()

get_filename_component(repository_root ".." ABSOLUTE BASE_DIR "${CMAKE_CURRENT_SOURCE_DIR}")
if(EXISTS "${repository_root}/server/cmd/gtmodinstall/main.go")
    find_program(GO_EXECUTABLE go REQUIRED)
    file(GLOB installer_sources CONFIGURE_DEPENDS
        "${repository_root}/server/cmd/gtmodinstall/*.go"
        "${repository_root}/server/internal/installer/*.go"
        "${repository_root}/server/internal/archive/*.go")
    set(installer_binary "${CMAKE_CURRENT_BINARY_DIR}/gtmodinstall${CMAKE_EXECUTABLE_SUFFIX}")
    add_custom_command(OUTPUT "${installer_binary}"
        COMMAND "${CMAKE_COMMAND}" -E env GOMAXPROCS=2 CGO_ENABLED=0 "${GO_EXECUTABLE}"
            build -p 1 -trimpath -o "${installer_binary}" ./server/cmd/gtmodinstall
        WORKING_DIRECTORY "${repository_root}"
        DEPENDS ${installer_sources} "${repository_root}/go.mod" "${repository_root}/go.sum"
        VERBATIM)
    add_custom_target(installer_helper DEPENDS "${installer_binary}")
    add_dependencies(gtmodmanager installer_helper)
    if(TARGET desktop_smoke)
        add_dependencies(desktop_smoke installer_helper)
        target_compile_definitions(desktop_smoke PRIVATE TEST_INSTALLER)
    endif()
endif()
