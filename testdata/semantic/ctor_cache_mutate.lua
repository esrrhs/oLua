local function f()
    local sum=0
    for i=1,10 do
        local rec={x=i,y=10}
        rec.x=i+1
        sum=sum+rec.x+rec.y
        sum=sum+rec.x+rec.y
    end
    return sum
end
return f()
