# Greenroom's .NET reference tool, built on LtiAdvantage. Build from the repository root:
#   docker build -f samples/dotnet-tool/Dockerfile -t greenroom-dotnet-tool .
FROM mcr.microsoft.com/dotnet/sdk:10.0@sha256:20ea3ff66cb468380b277c332b64cf816a385e44179a11f43fbd9385de4b0f60 AS build
WORKDIR /src
COPY samples/dotnet-tool/ ./
# packages.lock.json pins every package by hash (SAFE-07).
RUN dotnet restore DotnetTool.csproj --locked-mode
RUN dotnet publish DotnetTool.csproj -c Release -o /out --no-restore

FROM mcr.microsoft.com/dotnet/aspnet:10.0@sha256:482bca7e7729e4a3231f67968b91a9ae167943e8d9f1c9b3e8f4ec0216c3afeb
WORKDIR /app
COPY --from=build /out ./
ENV ASPNETCORE_URLS=http://+:3000
EXPOSE 3000
ENTRYPOINT ["dotnet", "DotnetTool.dll"]
