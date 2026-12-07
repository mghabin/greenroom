# Greenroom's .NET reference tool, built on LtiAdvantage. Build from the repository root:
#   docker build -f samples/dotnet-tool/Dockerfile -t greenroom-dotnet-tool .
FROM mcr.microsoft.com/dotnet/sdk:11.0@sha256:df45bb838cf806ad4436aac1bf2246187824dd6b87c7c6d08b35238a33a57112 AS build
WORKDIR /src
COPY samples/dotnet-tool/ ./
# packages.lock.json pins every package by hash (SAFE-07).
RUN dotnet restore DotnetTool.csproj --locked-mode
RUN dotnet publish DotnetTool.csproj -c Release -o /out --no-restore

FROM mcr.microsoft.com/dotnet/aspnet:10.0@sha256:446dbac5f41166b69462c29c109999b5bfc893993c4fe112cfe4a25e953272c5
WORKDIR /app
COPY --from=build /out ./
ENV ASPNETCORE_URLS=http://+:3000
EXPOSE 3000
ENTRYPOINT ["dotnet", "DotnetTool.dll"]
